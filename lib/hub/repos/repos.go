package repos

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// WireTypes are the bodies of the repositories' API, for the hub's schema.
var WireTypes = []reflect.Type{
	reflect.TypeFor[ReposBody](),
	reflect.TypeFor[instanceapi.GitReposReport](),
}

const (
	document        = "git_repos"
	documentVersion = 1
	persistDelay    = 5 * time.Second
	maxText         = 1024
)

// Repo is a clone of a repository on a machine.
type Repo struct {
	instanceapi.GitRepo
	Machine   string   `json:"machine,omitempty"`
	Instances []string `json:"instances" nullable:"false" doc:"The IDs of the instances that have it."`
}

// ReposBody is GET /api/repos.
type ReposBody struct {
	Repos []Repo `json:"repos" nullable:"false" doc:"The last used first."`
}

// Repos are the repositories of the hub's instances.
type Repos struct {
	writer *hubdb.DocumentWriter

	mu sync.Mutex
	// reports are each instance's, by its ID.
	reports map[string][]instanceapi.GitRepo
}

// New returns the repositories db keeps (nil keeps none).
func New(db *hubdb.DB) (*Repos, error) {
	r := &Repos{reports: map[string][]instanceapi.GitRepo{}}
	if db == nil {
		return r, nil
	}
	// The instances report again: a document that doesn't read is dropped.
	if _, err := hubdb.LoadDocument(db, document, documentVersion, &r.reports, true); err != nil {
		return nil, fmt.Errorf("the hub's database %s: read the git repositories: %w", db.Path(), err)
	}
	if r.reports == nil {
		r.reports = map[string][]instanceapi.GitRepo{}
	}
	r.writer = db.Document(document, documentVersion, func() ([]byte, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return json.Marshal(r.reports)
	}, persistDelay)
	return r, nil
}

// Close writes what changed.
func (r *Repos) Close() error {
	if r.writer == nil {
		return nil
	}
	return r.writer.Close()
}

func (r *Repos) mark() {
	if r.writer != nil {
		r.writer.Mark()
	}
}

// Decode reads a report's data. What isn't a repository's name and path is
// left out, whatever sent it: they go into prompts and to agents.
func Decode(data []byte) ([]instanceapi.GitRepo, error) {
	var report instanceapi.GitReposReport
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, err
	}
	if len(report.Repos) > instanceapi.MaxGitRepos {
		return nil, fmt.Errorf("over %d repositories", instanceapi.MaxGitRepos)
	}
	return slices.DeleteFunc(report.Repos, func(repo instanceapi.GitRepo) bool {
		return !strings.Contains(repo.Name, "/") || strings.ContainsAny(repo.Name, " @:") || repo.Path == "" ||
			slices.ContainsFunc([]string{repo.Name, repo.Host, repo.Path, repo.Branch}, func(text string) bool {
				return len(text) > maxText || strings.ContainsFunc(text, unicode.IsControl)
			})
	}), nil
}

// Take keeps the repositories of instance in place of those it had.
func (r *Repos) Take(instance string, repos []instanceapi.GitRepo) {
	r.mu.Lock()
	same := slices.EqualFunc(r.reports[instance], repos, func(a, b instanceapi.GitRepo) bool {
		return a.UsedAt.Equal(b.UsedAt) && a.Name == b.Name && a.Host == b.Host && a.Path == b.Path && a.Branch == b.Branch
	})
	if len(repos) == 0 {
		delete(r.reports, instance)
	} else {
		r.reports[instance] = repos
	}
	r.mu.Unlock()
	if !same {
		r.mark()
	}
}

// Forget drops what instance reported.
func (r *Repos) Forget(instance string) { r.Take(instance, nil) }

// List is every clone the instances have, one for those of a machine that
// say the same path, the last used first. machine names an instance's; one
// the hub doesn't know is left out.
func (r *Repos) List(machine func(instance string) (string, bool)) []Repo {
	r.mu.Lock()
	reports := maps.Clone(r.reports)
	r.mu.Unlock()
	type place struct{ machine, instance, name, path string }
	places := map[place]*Repo{}
	for _, instance := range slices.Sorted(maps.Keys(reports)) {
		name, ok := machine(instance)
		if !ok {
			continue
		}
		for _, repo := range reports[instance] {
			key := place{machine: name, name: repo.Name, path: repo.Path}
			if name == "" {
				// It doesn't say its machine: its own.
				key.instance = instance
			}
			known, ok := places[key]
			if !ok {
				places[key] = &Repo{GitRepo: repo, Machine: name, Instances: []string{instance}}
				continue
			}
			known.Instances = append(known.Instances, instance)
			if repo.UsedAt.After(known.UsedAt) {
				known.GitRepo = repo
			}
		}
	}
	list := make([]Repo, 0, len(places))
	for _, repo := range places {
		list = append(list, *repo)
	}
	slices.SortFunc(list, func(a, b Repo) int {
		if c := b.UsedAt.Compare(a.UsedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Name+"\x00"+a.Machine+"\x00"+a.Path, b.Name+"\x00"+b.Machine+"\x00"+b.Path)
	})
	return list
}

// Find are those of list called name: by owner and name, or the name alone,
// else those with name in it.
func Find(list []Repo, name string) []Repo {
	name = strings.ToLower(strings.TrimSpace(name))
	var exact, part []Repo
	for _, repo := range list {
		full := strings.ToLower(repo.Name)
		switch {
		case full == name || strings.HasSuffix(full, "/"+name):
			exact = append(exact, repo)
		case strings.Contains(full, name):
			part = append(part, repo)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return part
}

// Mount adds GET /api/repos.
func (r *Repos) Mount(router chi.Router, machine func(instance string) (string, bool)) {
	router.Get("/api/repos", func(w http.ResponseWriter, _ *http.Request) {
		jsonapi.Write(w, http.StatusOK, ReposBody{Repos: r.List(machine)})
	})
}
