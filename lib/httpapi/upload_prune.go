package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"time"
)

// Unused uploads are removed: a file the conversation (its messages, rich
// messages, timeline, requests and queue) doesn't refer to, by the
// checksum in its path or URL, once it is older than uploadGrace, which
// covers the drafts a browser keeps of a message being written. They are
// looked for on start, every uploadPruneInterval, and after the
// conversation was cleared.
const (
	uploadGrace         = 7 * 24 * time.Hour
	uploadPruneInterval = time.Hour
)

// pruneCandidates returns the checksum directories that are old enough to
// be removed, should nothing refer to them. Only what save makes counts:
// a real directory named by a checksum, holding regular files, none of
// them, nor the directory, changed since cutoff. Symlinks are never
// followed; anything else in the directory is left alone.
func (u *uploadStore) pruneCandidates(cutoff time.Time) ([]string, error) {
	root, err := os.OpenRoot(u.dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for checksum, at := range u.saved {
		if at.Before(cutoff) {
			delete(u.saved, checksum)
		}
	}
	var candidates []string
	for _, entry := range entries {
		checksum := entry.Name()
		if !entry.IsDir() || !uploadChecksumRe.MatchString(checksum) {
			continue
		}
		if _, ok := u.unusedFilesLocked(root, checksum, cutoff); ok {
			candidates = append(candidates, checksum)
		}
	}
	return candidates, nil
}

// unusedFilesLocked returns the files in the checksum directory, and
// whether it may be removed as of cutoff (see pruneCandidates). Caller
// holds u.mu.
func (u *uploadStore) unusedFilesLocked(root *os.Root, checksum string, cutoff time.Time) ([]fs.FileInfo, bool) {
	if at, ok := u.saved[checksum]; ok && !at.Before(cutoff) {
		return nil, false
	}
	info, err := root.Lstat(checksum)
	if err != nil || !info.IsDir() || !info.ModTime().Before(cutoff) {
		return nil, false
	}
	entries, err := fs.ReadDir(root.FS(), checksum)
	if err != nil {
		return nil, false
	}
	files := make([]fs.FileInfo, 0, len(entries))
	for _, entry := range entries {
		info, err := root.Lstat(path.Join(checksum, entry.Name()))
		if err != nil || !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			return nil, false
		}
		files = append(files, info)
	}
	return files, true
}

// prune removes the candidate directories that unused reports unused and
// that are still old enough, and returns how many files it removed and
// their size.
func (u *uploadStore) prune(candidates []string, unused func(checksum string) bool, cutoff time.Time) (int, int64, error) {
	root, err := os.OpenRoot(u.dir)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = root.Close() }()
	u.mu.Lock()
	defer u.mu.Unlock()
	count, size := 0, int64(0)
	var errs []error
	for _, checksum := range candidates {
		if !unused(checksum) {
			continue
		}
		// Checked again: a file may have been stored there since.
		files, ok := u.unusedFilesLocked(root, checksum, cutoff)
		if !ok {
			continue
		}
		for _, file := range files {
			if err := root.Remove(path.Join(checksum, file.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
				continue
			}
			count++
			size += file.Size()
		}
		if err := root.Remove(checksum); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return count, size, errors.Join(errs...)
}

// uploadRefs finds the checksums of stored files in what the conversation
// holds. A checksum is 16 hex digits; any run of them that contains one
// counts, so a reference is never missed for how it is written (a path, a
// URL, JSON).
type uploadRefs struct {
	candidates map[string]bool
	found      map[string]bool
}

func newUploadRefs(candidates []string) *uploadRefs {
	r := &uploadRefs{candidates: make(map[string]bool, len(candidates)), found: make(map[string]bool)}
	for _, c := range candidates {
		r.candidates[c] = true
	}
	return r
}

// scan notes the candidates text refers to.
func (r *uploadRefs) scan(text string) {
	const n = 16
	run := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		if '0' <= c && c <= '9' || 'a' <= c && c <= 'f' {
			run++
			if run >= n {
				if s := text[i+1-n : i+1]; r.candidates[s] {
					r.found[s] = true
				}
			}
			continue
		}
		run = 0
	}
}

// scanJSON notes the candidates v refers to, encoded as JSON.
func (r *uploadRefs) scanJSON(v any) bool {
	data, err := json.Marshal(v)
	if err != nil {
		return false
	}
	r.scan(string(data))
	return true
}

// uploadPruner removes the uploads the conversation no longer refers to.
// refs notes those it refers to, and reports false when it couldn't read
// all of it (Server.scanUploadRefs).
type uploadPruner struct {
	uploads *uploadStore
	logger  *slog.Logger
	refs    func(*uploadRefs) bool

	now  chan struct{} // nil until start
	done chan struct{} // closed once pruning stopped; nil until it starts
}

// start removes unused uploads now, before it returns, then every
// uploadPruneInterval and when asked to (request), until ctx ends. The
// run on start is done by the time NewServer returns, so nothing races
// it.
func (p *uploadPruner) start(ctx context.Context) {
	p.prune(time.Now())
	p.now = make(chan struct{}, 1)
	p.done = make(chan struct{})
	go func() {
		defer close(p.done)
		ticker := time.NewTicker(uploadPruneInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-p.now:
			}
			p.prune(time.Now())
		}
	}()
}

// request has the unused uploads removed soon, such as those of a
// conversation that was cleared.
func (p *uploadPruner) request() {
	if p.now == nil {
		return
	}
	select {
	case p.now <- struct{}{}:
	default:
	}
}

// wait returns once pruning stopped, after its context ended; at once if
// it never started.
func (p *uploadPruner) wait() {
	if p.done != nil {
		<-p.done
	}
}

// prune removes the uploads the conversation doesn't refer to that are
// older than uploadGrace as of now.
func (p *uploadPruner) prune(now time.Time) {
	cutoff := now.Add(-uploadGrace)
	candidates, err := p.uploads.pruneCandidates(cutoff)
	if err != nil {
		p.logger.Warn("Failed to look for unused uploads", "uploadDir", p.uploads.dir, "error", err)
		return
	}
	if len(candidates) == 0 {
		return
	}
	refs := newUploadRefs(candidates)
	if !p.refs(refs) {
		// Unsure what the conversation refers to: keep everything.
		p.logger.Warn("Failed to read the conversation for unused uploads; keeping them")
		return
	}
	count, size, err := p.uploads.prune(candidates, func(checksum string) bool { return !refs.found[checksum] }, cutoff)
	if err != nil {
		p.logger.Warn("Failed to remove unused uploads", "uploadDir", p.uploads.dir, "error", err)
	}
	if count > 0 {
		p.logger.Info("Removed unused uploads", "uploadDir", p.uploads.dir, "files", count, "bytes", size)
	}
}

// scanUploadRefs notes the uploads the conversation refers to, and reports
// false if it couldn't read all of it. What the server holds it reads
// under s.mu, under which a conversation is replaced (a restart, a switch
// of sessions) in one step; the earlier rich messages and timeline events
// it let go of, which don't change, it reads from the state database after.
func (s *Server) scanUploadRefs(refs *uploadRefs) bool {
	ok, richPos, eventID := s.scanHeldUploadRefs(refs)
	if s.stateDB == nil || !ok {
		return ok
	}
	if err := s.stateDB.EachEarlier(richPos, eventID, func(data []byte) error {
		refs.scan(string(data))
		return nil
	}); err != nil {
		s.logger.Warn("Failed to read the earlier conversation from the state database", "error", err)
		return false
	}
	return true
}

// scanHeldUploadRefs notes the uploads what the server holds of the
// conversation refers to, and returns where in the state database the
// rich messages and timeline events it holds start.
func (s *Server) scanHeldUploadRefs(refs *uploadRefs) (ok bool, richPos, eventID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The queue before the messages: a message that leaves the queue in
	// between is in the messages then.
	ok = refs.scanJSON(s.queue.Messages())
	for _, msg := range s.native.Messages() {
		refs.scan(msg.Message)
	}
	ok = refs.scanJSON(s.emitter.RichMessages()) && ok
	ok = refs.scanJSON(s.emitter.SessionEvents()) && ok
	ok = refs.scanJSON(s.emitter.Requests()) && ok
	// After the reads: what the emitter let go of in between is before
	// where it starts now.
	richPos, eventID = s.emitter.Held()
	return ok, richPos, eventID
}
