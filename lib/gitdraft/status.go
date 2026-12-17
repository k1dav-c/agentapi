package gitdraft

import (
	"context"
	"crypto/sha1" //nolint:gosec // git's object ids, not a security check.
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Area is where a change is: in the index, only in the working tree, in a
// file git doesn't track, or in a conflict.
type Area string

const (
	AreaStaged     Area = "staged"
	AreaUnstaged   Area = "unstaged"
	AreaUntracked  Area = "untracked"
	AreaConflicted Area = "conflicted"
)

// Change is how a file changed.
type Change string

const (
	ChangeModified    Change = "modified"
	ChangeAdded       Change = "added"
	ChangeDeleted     Change = "deleted"
	ChangeTypeChanged Change = "type_changed"
	ChangeUntracked   Change = "untracked"
	ChangeConflicted  Change = "conflicted"
)

// letter is the change's letter in a name-status list.
func (c Change) letter() string {
	switch c {
	case ChangeAdded, ChangeUntracked:
		return "A"
	case ChangeDeleted:
		return "D"
	case ChangeTypeChanged:
		return "T"
	case ChangeConflicted:
		return "U"
	case ChangeModified:
	}
	return "M"
}

// File is a changed file. A file with staged and unstaged changes is
// listed in both areas.
type File struct {
	// Path is relative to the repository's top directory, with slashes.
	Path   string
	Area   Area
	Change Change
}

// Status is what changed in the repository of a directory.
type Status struct {
	// Repo is whether the directory is in a git repository; the rest is
	// empty when it isn't.
	Repo bool
	// Root is the repository's top directory.
	Root string
	// Branch is the branch checked out, empty when HEAD is detached.
	Branch string
	// Head is HEAD's commit, empty before the first commit.
	Head string
	// Upstream is the branch's upstream (origin/main), if it has one.
	Upstream string
	// Base is the branch a pull request would likely go to (origin/main),
	// MergeBase where HEAD left it and Ahead the commits on HEAD since;
	// empty when none is found.
	Base      string
	MergeBase string
	Ahead     int
	// Files are the changes, staged first, at most MaxFiles.
	Files     []File
	Truncated bool
}

// MaxFiles is how many changed files Status lists.
const MaxFiles = 1000

// statusTimeout bounds what Status runs.
const statusTimeout = 15 * time.Second

// listLimit is how much of a list git prints Status reads (the index, a
// tree, the untracked files).
const listLimit = 64 << 20

// ReadStatus returns the changes in the repository dir is in, or a Status
// without Repo when it is in none.
func ReadStatus(ctx context.Context, dir string) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	r, st, err := open(ctx, dir)
	if err != nil || !st.Repo {
		return st, err
	}
	all, err := r.changes(ctx, st.Head)
	if err != nil {
		return Status{}, err
	}
	if len(all) > MaxFiles {
		all, st.Truncated = all[:MaxFiles], true
	}
	st.Files = all
	return st, nil
}

// open finds the repository of dir and reads its branch, HEAD, upstream
// and base.
func open(ctx context.Context, dir string) (repo, Status, error) {
	top, err := runGit(ctx, dir, 64<<10, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		if ctx.Err() != nil {
			return repo{}, Status{}, ctx.Err()
		}
		return repo{}, Status{}, nil
	}
	r := repo{root: strings.TrimSpace(top)}
	st := Status{Repo: true, Root: r.root}
	if head, err := r.git(ctx, 4<<10, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err == nil {
		st.Head = strings.TrimSpace(head)
	}
	if branch, err := r.git(ctx, 4<<10, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		st.Branch = strings.TrimSpace(branch)
	}
	if up, err := r.git(ctx, 4<<10, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"); err == nil {
		st.Upstream = strings.TrimSpace(up)
	}
	if st.Head != "" {
		st.Base, st.MergeBase, st.Ahead = r.base(ctx, st.Branch)
	}
	return r, st, nil
}

// base guesses the branch a pull request from branch would go to: the
// remote's default branch (origin/HEAD), else origin/main, origin/master,
// main or master, whichever exists first and isn't the branch itself.
func (r repo) base(ctx context.Context, branch string) (base, mergeBase string, ahead int) {
	var candidates []string
	if ref, err := r.git(ctx, 4<<10, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		candidates = append(candidates, strings.TrimSpace(ref))
	}
	candidates = append(candidates, "origin/main", "origin/master", "main", "master")
	for _, c := range candidates {
		if c == "" || c == branch || strings.HasPrefix(c, "-") {
			continue
		}
		if _, err := r.git(ctx, 4<<10, "rev-parse", "--verify", "--quiet", c+"^{commit}"); err != nil {
			continue
		}
		mb, err := r.git(ctx, 4<<10, "merge-base", "HEAD", c)
		if err != nil {
			continue
		}
		mergeBase = strings.TrimSpace(mb)
		if n, err := r.git(ctx, 4<<10, "rev-list", "--count", mergeBase+"..HEAD"); err == nil {
			ahead, _ = strconv.Atoi(strings.TrimSpace(n))
		}
		return c, mergeBase, ahead
	}
	return "", "", 0
}

// entry is a file in a tree or the index.
type entry struct {
	mode string
	oid  string
}

// readTree returns the files of the commit rev by path.
func (r repo) readTree(ctx context.Context, rev string) (map[string]entry, error) {
	files := map[string]entry{}
	if rev == "" {
		return files, nil
	}
	out, err := r.git(ctx, listLimit, "ls-tree", "-r", "-z", "--full-tree", rev)
	if err != nil {
		return nil, err
	}
	for rec := range strings.SplitSeq(out, "\x00") {
		// <mode> SP <type> SP <oid> TAB <path>
		meta, path, ok := strings.Cut(rec, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 {
			continue
		}
		files[path] = entry{mode: fields[0], oid: fields[2]}
	}
	return files, nil
}

// indexEntry is a file in the index with the stat data git keeps of its
// working copy.
type indexEntry struct {
	entry
	path  string
	stage string
	// mtime as seconds and nanoseconds, size modulo 2^32, as the index
	// keeps them.
	mtimeSec, mtimeNsec, size uint32
	flags                     uint64
}

// The index entry flags that change how a file is compared (git's
// cache.h): assume-unchanged, intent-to-add and skip-worktree.
const (
	flagValid       = 0x8000
	flagIntentToAdd = 1 << 29
	flagSkip        = 1 << 30
)

// readIndex returns the index's entries, from ls-files --stage --debug:
// "<mode> <oid> <stage>\t<path>\0" followed by five lines of stat data.
func (r repo) readIndex(ctx context.Context) ([]indexEntry, error) {
	out, err := r.git(ctx, listLimit, "ls-files", "-z", "--stage", "--debug")
	if err != nil {
		return nil, err
	}
	var entries []indexEntry
	for out != "" {
		head, rest, ok := strings.Cut(out, "\x00")
		if !ok {
			break
		}
		meta, path, _ := strings.Cut(head, "\t")
		fields := strings.Fields(meta)
		e := indexEntry{path: path}
		if len(fields) == 3 {
			e.mode, e.oid, e.stage = fields[0], fields[1], fields[2]
		}
		// The five lines of stat data.
		for range 5 {
			line, next, _ := strings.Cut(rest, "\n")
			rest = next
			for part := range strings.SplitSeq(strings.TrimSpace(line), "\t") {
				name, value, _ := strings.Cut(part, ": ")
				switch name {
				case "mtime":
					sec, nsec, _ := strings.Cut(value, ":")
					e.mtimeSec, e.mtimeNsec = parseUint32(sec), parseUint32(nsec)
				case "size":
					e.size = parseUint32(value)
				case "flags":
					e.flags, _ = strconv.ParseUint(value, 16, 64)
				}
			}
		}
		out = rest
		if e.mode != "" {
			entries = append(entries, e)
		}
	}
	return entries, nil
}

func parseUint32(s string) uint32 {
	n, _ := strconv.ParseUint(s, 10, 32)
	return uint32(n)
}

// untracked returns the files git doesn't track and doesn't ignore.
func (r repo) untracked(ctx context.Context) ([]string, error) {
	out, err := r.git(ctx, listLimit, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil && !errors.Is(err, errTooLarge) {
		return nil, err
	}
	var paths []string
	for p := range strings.SplitSeq(out, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// changes compares HEAD (head, empty before the first commit) with the
// index and the index with the working tree, and lists the untracked
// files.
func (r repo) changes(ctx context.Context, head string) ([]File, error) {
	tree, err := r.readTree(ctx, head)
	if err != nil {
		return nil, err
	}
	index, err := r.readIndex(ctx)
	if err != nil {
		return nil, err
	}
	indexChanged := indexTime(ctx, r)
	root, err := os.OpenRoot(r.root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	var staged, unstaged, conflicted []File
	inIndex := map[string]bool{}
	for _, e := range index {
		if inIndex[e.path] {
			continue
		}
		inIndex[e.path] = true
		if e.stage != "0" {
			conflicted = append(conflicted, File{Path: e.path, Area: AreaConflicted, Change: ChangeConflicted})
			continue
		}
		if e.flags&flagIntentToAdd != 0 {
			unstaged = append(unstaged, File{Path: e.path, Area: AreaUnstaged, Change: ChangeAdded})
			continue
		}
		if c, ok := compareEntries(tree[e.path], e.entry); ok {
			staged = append(staged, File{Path: e.path, Area: AreaStaged, Change: c})
		}
		if e.flags&(flagValid|flagSkip) != 0 || e.mode == "160000" {
			// Assumed unchanged, outside a sparse checkout, or a
			// submodule.
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if c, changed := compareWorktree(root, e, indexChanged); changed {
			unstaged = append(unstaged, File{Path: e.path, Area: AreaUnstaged, Change: c})
		}
	}
	for path := range tree {
		if !inIndex[path] {
			staged = append(staged, File{Path: path, Area: AreaStaged, Change: ChangeDeleted})
		}
	}
	untracked, err := r.untracked(ctx)
	if err != nil {
		return nil, err
	}
	byPath := func(a, b File) int { return strings.Compare(a.Path, b.Path) }
	slices.SortFunc(staged, byPath)
	files := slices.Concat(conflicted, staged, unstaged)
	for _, p := range untracked {
		files = append(files, File{Path: p, Area: AreaUntracked, Change: ChangeUntracked})
	}
	return files, nil
}

// compareEntries says how a file changed from old (zero: not there) to
// cur, and whether it did.
func compareEntries(old, cur entry) (Change, bool) {
	switch {
	case old.mode == "":
		return ChangeAdded, true
	case cur.mode == "":
		return ChangeDeleted, true
	case fileType(old.mode) != fileType(cur.mode):
		return ChangeTypeChanged, true
	case old.oid != cur.oid || old.mode != cur.mode:
		return ChangeModified, true
	}
	return "", false
}

// fileType is the kind of file a git mode names: 100644 and 100755 are
// both regular files.
func fileType(mode string) string {
	if strings.HasPrefix(mode, "100") {
		return "file"
	}
	return mode
}

// indexTime returns when the index was last written; a file changed since
// then may have changed without its stat data showing it ("racily clean").
func indexTime(ctx context.Context, r repo) time.Time {
	out, err := r.git(ctx, 64<<10, "rev-parse", "--git-path", "index")
	if err != nil {
		return time.Time{}
	}
	path := strings.TrimSpace(out)
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.root, path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// compareWorktree says whether the working copy of e differs from the
// index, and how. Unchanged stat data (size and mtime, the file not changed
// since the index was written) means unchanged; otherwise the file's bytes
// are hashed as git hashes a blob and compared with the index's object id.
// The working copy is read inside the repository (root), never through a
// symlink out of it; a path git can't reach counts as deleted.
func compareWorktree(root *os.Root, e indexEntry, indexChanged time.Time) (Change, bool) {
	rel := filepath.FromSlash(e.path)
	info, err := root.Lstat(rel)
	if err != nil {
		return ChangeDeleted, true
	}
	isLink := info.Mode()&fs.ModeSymlink != 0
	switch {
	case e.mode == "120000" && !isLink, e.mode != "120000" && (isLink || !info.Mode().IsRegular()):
		if info.IsDir() && e.mode != "120000" {
			// A file replaced by a directory: the file is gone.
			return ChangeDeleted, true
		}
		return ChangeTypeChanged, true
	}
	if !isLink && (info.Mode()&0o111 != 0) != (e.mode == "100755") {
		return ChangeModified, true
	}
	mtime := info.ModTime()
	if uint32(info.Size()) == e.size && uint32(mtime.Unix()) == e.mtimeSec && uint32(mtime.Nanosecond()) == e.mtimeNsec &&
		!indexChanged.IsZero() && mtime.Before(indexChanged) {
		return "", false
	}
	if uint32(info.Size()) != e.size && !isLink {
		return ChangeModified, true
	}
	same, err := sameBlob(root, rel, isLink, e.oid)
	if err != nil || !same {
		return ChangeModified, true
	}
	return "", false
}

// sameBlob reports whether the working copy rel (a symlink's target for a
// link) is the blob oid, byte for byte.
func sameBlob(root *os.Root, rel string, isLink bool, oid string) (bool, error) {
	var h hash.Hash
	switch len(oid) {
	case 2 * sha1.Size:
		h = sha1.New() //nolint:gosec // git's object ids.
	case 2 * sha256.Size:
		h = sha256.New()
	default:
		return false, fmt.Errorf("unexpected object id %q", oid)
	}
	if isLink {
		target, err := root.Readlink(rel)
		if err != nil {
			return false, err
		}
		_, _ = fmt.Fprintf(h, "blob %d\x00%s", len(target), filepath.ToSlash(target))
		return hex.EncodeToString(h.Sum(nil)) == oid, nil
	}
	f, err := root.Open(rel)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	_, _ = fmt.Fprintf(h, "blob %d\x00", info.Size())
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == oid, nil
}
