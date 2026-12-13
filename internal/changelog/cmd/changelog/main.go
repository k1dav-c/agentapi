// Command changelog is the Release workflow's tool for CHANGELOG.md:
//
//	changelog notes CHANGELOG.md
//	    prints the entries under "## Unreleased" (nothing when there are none)
//	changelog release -at <CHANGELOG.md at the released commit> -version X.Y.Z CHANGELOG.md
//	    moves the entries released then under "## vX.Y.Z", in place
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/coder/agentapi/internal/changelog"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "changelog:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: changelog notes|release ...")
	}
	switch args[0] {
	case "notes":
		if len(args) != 2 {
			return fmt.Errorf("usage: changelog notes CHANGELOG.md")
		}
		text, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		if notes := changelog.Notes(string(text)); notes != "" {
			fmt.Println(notes)
		}
		return nil
	case "release":
		fs := flag.NewFlagSet("release", flag.ContinueOnError)
		at := fs.String("at", "", "CHANGELOG.md at the released commit")
		version := fs.String("version", "", "the version released, X.Y.Z")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *at == "" || *version == "" || fs.NArg() != 1 {
			return fmt.Errorf("usage: changelog release -at FILE -version X.Y.Z CHANGELOG.md")
		}
		atText, err := os.ReadFile(*at)
		if err != nil {
			return err
		}
		path := fs.Arg(0)
		latest, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out, err := changelog.Release(string(atText), string(latest), *version)
		if err != nil {
			return err
		}
		if out == string(latest) {
			return nil
		}
		return os.WriteFile(path, []byte(out), 0o644)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}
