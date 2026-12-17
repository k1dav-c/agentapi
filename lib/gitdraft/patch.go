package gitdraft

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// The limits of a patch: how large a file's side is included, how much of
// both sides in all, how many files, and how much of git's diff is read.
const (
	maxSideBytes  = 1 << 20
	maxSidesBytes = 32 << 20
	maxPatchFiles = 300
	maxPatchBytes = 8 << 20
)

// side is one version of a file: its content, or a note in its place.
type side struct {
	exists  bool
	content []byte
}

// tooLarge is the stand-in for a side past maxSideBytes.
func tooLarge(size int64) side {
	return side{exists: true, content: fmt.Appendf(nil, "(%d bytes, too large to include)\n", size)}
}

// patch returns the unified diff of paths from the commit from (empty: no
// commit, every file is new) to the index (toIndex) or the working tree,
// and the paths it left out (past maxPatchFiles or maxSidesBytes).
// Neither side is read through git's filters: the old side and the
// index's are objects git prints as they are (cat-file), the working
// copies are read inside the repository, and both are diffed outside it
// (diffSides).
func (r repo) patch(ctx context.Context, from string, toIndex bool, paths []string) (string, []string, error) {
	var omitted []string
	if len(paths) > maxPatchFiles {
		paths, omitted = paths[:maxPatchFiles], paths[maxPatchFiles:]
	}
	var specs []string
	for _, p := range paths {
		if strings.ContainsAny(p, "\n\r") {
			// cat-file --batch reads one name per line.
			continue
		}
		if from != "" {
			specs = append(specs, from+":"+p)
		}
		if toIndex {
			specs = append(specs, ":"+p)
		}
	}
	objects, err := r.catFiles(ctx, specs)
	if err != nil {
		return "", nil, err
	}
	root, err := os.OpenRoot(r.root)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = root.Close() }()

	tmp, err := os.MkdirTemp("", "agentapi-gitdraft-")
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	total := 0
	for i, p := range paths {
		if strings.ContainsAny(p, "\n\r") {
			omitted = append(omitted, p)
			continue
		}
		var a, b side
		if from != "" {
			a = objects[from+":"+p]
		}
		if toIndex {
			b = objects[":"+p]
		} else {
			b = readWorking(root, p)
		}
		if total += len(a.content) + len(b.content); total > maxSidesBytes {
			omitted = append(omitted, paths[i:]...)
			break
		}
		for _, s := range []struct {
			dir string
			side
		}{{"a", a}, {"b", b}} {
			if !s.exists {
				continue
			}
			full := filepath.Join(tmp, s.dir, filepath.FromSlash(p))
			if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
				return "", nil, err
			}
			if err := os.WriteFile(full, s.content, 0o600); err != nil {
				return "", nil, err
			}
		}
	}
	out, err := diffSides(ctx, tmp)
	return out, omitted, err
}

// readWorking reads the working copy of p: a regular file's bytes, a
// symlink's target, nothing when it isn't there or is something else (a
// directory, a submodule).
func readWorking(root *os.Root, p string) side {
	rel := filepath.FromSlash(p)
	info, err := root.Lstat(rel)
	if err != nil {
		return side{}
	}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := root.Readlink(rel)
		if err != nil {
			return side{}
		}
		return side{exists: true, content: []byte(filepath.ToSlash(target))}
	case !info.Mode().IsRegular():
		return side{}
	case info.Size() > maxSideBytes:
		return tooLarge(info.Size())
	}
	f, err := root.Open(rel)
	if err != nil {
		return side{}
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxSideBytes+1))
	if err != nil {
		return side{}
	}
	if len(data) > maxSideBytes {
		return tooLarge(int64(len(data)))
	}
	return side{exists: true, content: data}
}

// catFiles returns the objects specs name ("HEAD:path", ":path"), as
// `git cat-file --batch` prints them, without filters: those it doesn't
// find are missing from the map.
func (r repo) catFiles(ctx context.Context, specs []string) (map[string]side, error) {
	objects := map[string]side{}
	if len(specs) == 0 {
		return objects, nil
	}
	args := append(append([]string{}, gitArgs...), "-C", r.root, "cat-file", "--batch")
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = gitEnv()
	cmd.Stdin = strings.NewReader(strings.Join(specs, "\n") + "\n")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	readErr := readBatch(bufio.NewReader(stdout), specs, objects)
	if readErr != nil {
		// Let git end rather than block on a full pipe.
		_, _ = io.Copy(io.Discard, stdout)
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("git cat-file: %w", err)
	}
	return objects, readErr
}

// readBatch reads cat-file --batch's answer to specs, in order: a header
// "<oid> <type> <size>" and the content, or "<spec> missing".
func readBatch(out *bufio.Reader, specs []string, objects map[string]side) error {
	for _, spec := range specs {
		header, err := out.ReadString('\n')
		if err != nil {
			return fmt.Errorf("git cat-file: %w", err)
		}
		fields := strings.Fields(header)
		if len(fields) != 3 {
			// missing, ambiguous: not there.
			continue
		}
		size, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil {
			return fmt.Errorf("git cat-file: header %q", header)
		}
		var s side
		if size > maxSideBytes {
			if _, err := io.CopyN(io.Discard, out, size); err != nil {
				return err
			}
			s = tooLarge(size)
		} else {
			data := make([]byte, size)
			if _, err := io.ReadFull(out, data); err != nil {
				return err
			}
			s = side{exists: true, content: data}
		}
		if fields[1] == "commit" {
			// A submodule.
			s = side{exists: true, content: []byte("Subproject commit " + fields[0] + "\n")}
		} else if fields[1] != "blob" {
			s = side{}
		}
		if _, err := out.Discard(1); err != nil {
			return err
		}
		if s.exists {
			objects[spec] = s
		}
	}
	return nil
}

// diffSides diffs the copies in dir/a and dir/b with git diff --no-index,
// outside any repository and without the user's configuration (no
// external diff, no textconv), and names each file as git diff does
// (a/path b/path). Past maxPatchBytes the patch is cut.
func diffSides(ctx context.Context, dir string) (string, error) {
	for _, d := range []string{"a", "b"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return "", err
		}
	}
	cmd := exec.CommandContext(ctx, "git",
		"-c", "core.quotepath=off", "-c", "core.attributesFile="+os.DevNull,
		"diff", "--no-index", "--no-prefix", "--no-color", "--no-ext-diff", "--no-textconv", "--", "a", "b")
	cmd.Dir = dir
	cmd.Env = append(gitEnv(),
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
	stdout := &cappedBuffer{max: maxPatchBytes}
	stderr := &cappedBuffer{max: 4 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	// Exit status 1 is how diff --no-index says the files differ.
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		err = nil
	}
	if err != nil {
		return "", fmt.Errorf("git diff: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	text := cutRunes(stdout.String(), maxPatchBytes)
	if stdout.dropped {
		// Without the last line, which may be cut.
		if i := strings.LastIndexByte(text, '\n'); i >= 0 {
			text = text[:i+1]
		}
		text += "...(the rest of the diff is omitted)\n"
	}
	return fixHeaders(text), nil
}

// fixHeaders names a file that is only on one side "a/path b/path" in its
// diff --git line, as git diff does, rather than after the side's copy
// ("a/path a/path", "b/path b/path").
func fixHeaders(diff string) string {
	lines := strings.SplitAfter(diff, "\n")
	for i, line := range lines {
		rest, ok := strings.CutPrefix(line, "diff --git ")
		if !ok {
			continue
		}
		body := strings.TrimRight(rest, "\n")
		half := (len(body) - 1) / 2
		if len(body)%2 == 0 || body[half] != ' ' || body[:half] != body[half+1:] {
			continue
		}
		name := body[:half]
		if p, ok := strings.CutPrefix(name, "a/"); ok {
			name = p
		} else if p, ok := strings.CutPrefix(name, "b/"); ok {
			name = p
		} else {
			continue
		}
		lines[i] = "diff --git a/" + name + " b/" + name + rest[len(body):]
	}
	return strings.Join(lines, "")
}
