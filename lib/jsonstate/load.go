// Package jsonstate keeps a program's state in a JSON file: Load reads it
// under the file's policy for a damaged file or another version, Writer
// writes it in the background, and WriteFile replaces it at once. The hub
// (lib/hub), its dispatch (lib/dispatch) and the launcher (lib/host) keep
// their files with it; each declares its policy next to the file's type.
package jsonstate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/coder/agentapi/lib/atomicfile"
)

// Damaged is what Load does with a file that doesn't parse, or is of a
// version the program doesn't read.
type Damaged int

const (
	// Fail returns the error: the program doesn't start rather than lose
	// what the file keeps.
	Fail Damaged = iota
	// Aside moves the file to <path>.corrupt-<time> and starts empty: a
	// program that stopped on it would stop again at every restart.
	Aside
	// Drop starts empty and leaves the file for the next write to
	// replace.
	Drop
)

// Options are a file's policy.
type Options struct {
	// Version is the version the file is written with, its top-level
	// "version"; 0 checks none. A file of another version is damaged.
	Version int
	// Unversioned reads a file without a version as Version's: one written
	// before the file had one.
	Unversioned bool
	// NewerFails returns a file of a newer version as a *VersionError
	// whatever OnDamaged says, rather than lose what it keeps.
	NewerFails bool
	// Program names what reads the file in a *VersionError ("hub").
	Program string
	// OnDamaged is what a damaged file does; Fail by default.
	OnDamaged Damaged
	// KeepBak copies a file that loads to <path>.bak, for a change that
	// goes wrong (an edit by hand, an older program that drops a field).
	KeepBak bool
	// Now is the time in the name of a file moved aside; time.Now by
	// default.
	Now func() time.Time
}

// Result is what Load found.
type Result struct {
	// Loaded is whether v has the file's content.
	Loaded bool
	// Damaged is why a file Aside or Drop left out didn't load.
	Damaged error
	// MovedTo is where Aside moved it.
	MovedTo string
	// BakErr is the failure to keep the .bak of a file that loaded.
	BakErr error
}

// VersionError is a file of a version the program doesn't read.
type VersionError struct {
	Path    string
	Version int
	Want    int
	Program string
}

func (e *VersionError) Error() string {
	program := e.Program
	if program == "" {
		program = "program"
	}
	return fmt.Sprintf("read %s: version %d, this %s reads %d", e.Path, e.Version, program, e.Want)
}

// Newer reports whether the file is of a newer version.
func (e *VersionError) Newer() bool { return e.Version > e.Want }

// Load reads the JSON file at path into v, a pointer. A missing file
// leaves v as it is. An error reading it is returned. A damaged file
// (one that doesn't parse, or of another version) is returned with Fail,
// or leaves v zero with Aside and Drop, which Result.Damaged says.
func Load(path string, v any, opts Options) (Result, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Result{}, nil
	}
	if err != nil {
		return Result{}, err
	}
	damaged := Decode(path, data, v, opts)
	var version *VersionError
	if damaged == nil {
		res := Result{Loaded: true}
		if opts.KeepBak {
			res.BakErr = WriteFile(path+".bak", data)
		}
		return res, nil
	}
	if errors.As(damaged, &version) && version.Newer() && opts.NewerFails {
		return Result{}, damaged
	}
	switch opts.OnDamaged {
	case Aside:
		reflect.ValueOf(v).Elem().SetZero()
		now := time.Now
		if opts.Now != nil {
			now = opts.Now
		}
		aside := path + ".corrupt-" + now().UTC().Format("20060102T150405Z")
		if err := os.Rename(path, aside); err != nil {
			return Result{}, fmt.Errorf("%w; moving it aside failed: %w", damaged, err)
		}
		return Result{Damaged: damaged, MovedTo: aside}, nil
	case Drop:
		reflect.ValueOf(v).Elem().SetZero()
		return Result{Damaged: damaged}, nil
	case Fail:
	}
	return Result{}, damaged
}

// Decode parses data, the content of the file path (or what a store calls
// it), into v and checks its version as Load does: a damaged file is the
// error.
func Decode(path string, data []byte, v any, opts Options) error {
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if opts.Version == 0 {
		return nil
	}
	var head struct {
		Version *int `json:"version"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	version := 0
	if head.Version != nil {
		version = *head.Version
	} else if opts.Unversioned {
		version = opts.Version
	}
	if version != opts.Version {
		return &VersionError{Path: path, Version: version, Want: opts.Version, Program: opts.Program}
	}
	return nil
}

// WriteFile replaces path with data at once (0600), making its directory
// (0700) if needed: path is the old data or the new, never part of either.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(path, "."+filepath.Base(path)+"-*", data)
}
