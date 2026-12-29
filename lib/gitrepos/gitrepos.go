package gitrepos

import (
	"bufio"
	"context"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/coder/agentapi/lib/instanceapi"
)

const (
	// depth is how many levels below the directory are looked at.
	depth = 3
	// maxDirs bounds the directories read, for a directory such as /.
	maxDirs = 5000
	// maxGitFile bounds what is read of one of git's files.
	maxGitFile = 256 << 10
	// maxName and maxText are the longest repository name, and path or
	// branch, in bytes.
	maxName = 200
	maxText = 1024
)

// skipped are directories no one keeps clones of their own in.
var skipped = []string{"node_modules", "vendor", "venv", "__pycache__"}

// Scan returns the repositories with an origin that dir is in, or that are
// up to three levels below it, the last used first, at most
// instanceapi.MaxGitRepos. The worktrees of one repository are one, where
// it was last used.
func Scan(ctx context.Context, dir string) []instanceapi.GitRepo {
	s := &scanner{ctx: ctx, found: map[string]instanceapi.GitRepo{}}
	for up := dir; !s.consider(up); up = filepath.Dir(up) {
		if up == filepath.Dir(up) {
			break
		}
	}
	s.below(dir, 1)
	repos := make([]instanceapi.GitRepo, 0, len(s.found))
	for _, repo := range s.found {
		repos = append(repos, repo)
	}
	slices.SortFunc(repos, func(a, b instanceapi.GitRepo) int {
		if c := b.UsedAt.Compare(a.UsedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	return repos[:min(len(repos), instanceapi.MaxGitRepos)]
}

type scanner struct {
	ctx  context.Context
	dirs int
	// found are the repositories by the directory git keeps them in, which
	// their worktrees share.
	found map[string]instanceapi.GitRepo
}

// below looks at the directories in dir, which are level below the first.
func (s *scanner) below(dir string, level int) {
	if s.dirs++; s.dirs > maxDirs || s.ctx.Err() != nil {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || strings.HasPrefix(name, ".") || slices.Contains(skipped, name) {
			continue
		}
		path := filepath.Join(dir, name)
		// What a repository has inside is its own.
		if !s.consider(path) && level < depth {
			s.below(path, level+1)
		}
	}
}

// consider keeps the repository checked out in dir, and reports whether
// there is one.
func (s *scanner) consider(dir string) bool {
	gitDir, ok := gitDirOf(dir)
	if !ok {
		return false
	}
	common := gitDir
	if shared := strings.TrimSpace(readGit(filepath.Join(gitDir, "commondir"))); shared != "" {
		common = within(gitDir, shared)
	}
	host, name, ok := ParseRemote(originURL(readGit(filepath.Join(common, "config"))))
	if !ok || len(dir) > maxText {
		return true
	}
	repo := instanceapi.GitRepo{Name: name, Host: host, Path: dir}
	if branch, ok := strings.CutPrefix(strings.TrimSpace(readGit(filepath.Join(gitDir, "HEAD"))), "ref: refs/heads/"); ok && len(branch) <= maxText {
		repo.Branch = branch
	}
	for _, file := range []string{"HEAD", "index", filepath.Join("logs", "HEAD")} {
		if info, err := os.Stat(filepath.Join(gitDir, file)); err == nil && info.ModTime().After(repo.UsedAt) {
			repo.UsedAt = info.ModTime().UTC().Truncate(time.Second)
		}
	}
	if known, ok := s.found[common]; !ok || repo.UsedAt.After(known.UsedAt) {
		s.found[common] = repo
	}
	return true
}

// gitDirOf is where git keeps what it knows of the checkout in dir: its
// .git, or for a worktree the directory its .git file names. A submodule
// isn't a repository of its own here.
func gitDirOf(dir string) (string, bool) {
	path := filepath.Join(dir, ".git")
	info, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	if info.IsDir() {
		return path, true
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(readGit(path)), "gitdir: ")
	if !ok {
		return "", false
	}
	gitDir := within(dir, target)
	return gitDir, !strings.Contains(filepath.ToSlash(gitDir), "/.git/modules/")
}

// within is path as seen from dir.
func within(dir, path string) string {
	path = filepath.FromSlash(path)
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

// readGit reads one of git's files; what isn't a regular file is empty.
func readGit(path string) string {
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxGitFile))
	if err != nil {
		return ""
	}
	return string(data)
}

// originURL is the URL of the remote origin in a git config.
func originURL(config string) string {
	origin := false
	lines := bufio.NewScanner(strings.NewReader(config))
	lines.Buffer(nil, maxGitFile)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if strings.HasPrefix(line, "[") {
			origin = line == `[remote "origin"]`
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if origin && ok && strings.EqualFold(strings.TrimSpace(key), "url") {
			return strings.Trim(strings.TrimSpace(value), `"`)
		}
	}
	return ""
}

// ParseRemote is the host and the path (owner/name) of a remote's URL:
// scheme://user:password@host:port/path or user@host:path. A directory on
// the machine is none.
func ParseRemote(remote string) (host, name string, ok bool) {
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil {
			return "", "", false
		}
		host, name = u.Hostname(), u.Path
	} else {
		host, name, ok = strings.Cut(remote, ":")
		host = host[strings.LastIndex(host, "@")+1:]
		// One letter is a Windows drive; a slash first, a path with a colon.
		if !ok || len(host) < 2 || strings.ContainsAny(host, `/\`) {
			return "", "", false
		}
	}
	name = strings.TrimSuffix(strings.Trim(name, "/"), ".git")
	if host == "" || !strings.Contains(name, "/") || len(name) > maxName || len(host) > maxName || strings.ContainsFunc(host+name, func(r rune) bool {
		return !unicode.IsPrint(r) || r == ' ' || r == '@' || r == ':'
	}) {
		return "", "", false
	}
	return strings.ToLower(host), name, true
}
