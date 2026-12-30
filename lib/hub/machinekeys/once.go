package machinekeys

import (
	"database/sql"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// persistInterval is how soon the database has what was taken.
const persistInterval = time.Second

// taken remembers what the hub took once, an event by its delivery ID and
// any other request by its signature, each until its signature no longer
// holds: a copy of it is refused until then. It keeps them in the
// database, so a hub that restarts still refuses a copy of what it took
// just before. Each goes when it expires, not to make room: a count-capped
// list would forget one whose signature still holds.
type taken struct {
	mu sync.Mutex
	// seen is when each ID's signature stops holding.
	seen map[string]time.Time
	// added are the IDs the database doesn't have yet; marker has them
	// written (nil keeps none).
	added  map[string]struct{}
	marker *hubdb.Marker
	now    func() time.Time
}

// newTaken returns what was taken as db keeps it (nil keeps nothing), if
// its signature still holds at now.
func newTaken(db *hubdb.DB, now func() time.Time) (*taken, error) {
	t := &taken{seen: map[string]time.Time{}, added: map[string]struct{}{}, now: now}
	if db == nil {
		return t, nil
	}
	err := hubdb.Each(db.SQL(), "SELECT id, expires FROM deliveries", func(scan func(...any) error) error {
		var id string
		var expires int64
		if err := scan(&id, &expires); err != nil {
			return err
		}
		if at := time.Unix(expires, 0); at.After(now()) {
			t.seen[id] = at
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("the hub's database %s: read what the hub took already: %w", db.Path(), err)
	}
	t.marker = db.Register("the requests the hub took", t, persistInterval)
	return t, nil
}

// add reports whether id is new, and remembers it until expires.
func (t *taken) add(id string, expires time.Time) bool {
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if until, ok := t.seen[id]; ok && until.After(now) {
		return false
	}
	for other, until := range t.seen {
		if !until.After(now) {
			delete(t.seen, other)
		}
	}
	t.seen[id] = expires
	if t.marker != nil {
		t.added[id] = struct{}{}
		t.marker.Mark()
	}
	return true
}

// Persist writes the IDs taken since, and forgets those expired, in tx (a
// hubdb.Part).
func (t *taken) Persist(tx *sql.Tx) (func(bool), error) {
	t.mu.Lock()
	added := make(map[string]time.Time, len(t.added))
	for id := range t.added {
		if until, ok := t.seen[id]; ok {
			added[id] = until
		}
	}
	clear(t.added)
	t.mu.Unlock()
	done := func(committed bool) {
		if !committed {
			t.mu.Lock()
			for id := range added {
				t.added[id] = struct{}{}
			}
			t.mu.Unlock()
		}
	}
	for id, until := range added {
		if _, err := tx.Exec("INSERT INTO deliveries (id, expires) VALUES (?, ?) ON CONFLICT (id) DO UPDATE SET expires = excluded.expires", id, until.Unix()); err != nil {
			return done, err
		}
	}
	_, err := tx.Exec("DELETE FROM deliveries WHERE expires <= ?", t.now().Unix())
	return done, err
}

// Once reports whether the hub hasn't taken the event with the delivery ID
// id yet, and takes it: until expires, when its signature stops holding, it
// is refused.
func (k *Keys) Once(id string, expires time.Time) bool { return k.taken.add(id, expires) }

// OnceSigned is Once for a verified request with no ID, told by its
// signature, which covers the body and its time: it holds for
// 2*instanceapi.MaxSkew at most.
func (k *Keys) OnceSigned(header http.Header) bool {
	return k.taken.add("signature:"+header.Get(instanceapi.HeaderSignature), k.config.Now().Add(2*instanceapi.MaxSkew))
}

// Close writes what was taken since the last write.
func (k *Keys) Close() error { return k.taken.marker.Flush() }
