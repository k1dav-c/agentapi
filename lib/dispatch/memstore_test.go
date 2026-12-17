package dispatch

import (
	"slices"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/github"
)

// memStore is a Store in memory, for the tests: a Service made again on it
// reads what the writers of the ones before had written, their pending
// changes included.
type memStore struct {
	mu      sync.Mutex
	state   []byte
	app     []byte
	writers []*memWriter
}

func (m *memStore) LoadState() ([]byte, error) {
	m.mu.Lock()
	writers := slices.Clone(m.writers)
	m.mu.Unlock()
	for _, w := range writers {
		if err := w.Flush(); err != nil {
			return nil, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.state), nil
}

func (m *memStore) StateWriter(snapshot func() ([]byte, error), _ time.Duration) StateWriter {
	w := &memWriter{store: m, snapshot: snapshot}
	m.mu.Lock()
	m.writers = append(m.writers, w)
	m.mu.Unlock()
	return w
}

func (m *memStore) LoadApp() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.app), nil
}

func (m *memStore) SaveApp(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.app = slices.Clone(data)
	return nil
}

// savedApp is the GitHub App the store keeps; nil for none.
func (m *memStore) savedApp() (*github.App, error) {
	data, _ := m.LoadApp()
	if data == nil {
		return nil, nil
	}
	return parseApp("the GitHub App", data)
}

// memWriter writes its service's state to the store when flushed: Mark
// only notes the change, as it is called with the service's lock held.
type memWriter struct {
	store    *memStore
	snapshot func() ([]byte, error)

	mu      sync.Mutex
	pending bool
}

func (w *memWriter) Mark() {
	w.mu.Lock()
	w.pending = true
	w.mu.Unlock()
}

func (w *memWriter) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.pending {
		return nil
	}
	data, err := w.snapshot()
	if err != nil {
		return err
	}
	w.pending = false
	w.store.mu.Lock()
	w.store.state = data
	w.store.mu.Unlock()
	return nil
}

func (w *memWriter) Close() error { return w.Flush() }
