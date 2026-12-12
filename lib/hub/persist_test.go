package hub

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// The file of instances of a hub before the database imports: the
// {version: 1} envelope with each instance's token and group, kept as it
// was in .bak and, once imported, as .pre-sqlite for a downgrade. The
// database keeps the changes after it.
func TestStateFileFormats(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	path := filepath.Join(t.TempDir(), "instances.json")
	legacy := `{"version": 1, "instances": [{"id": "dev:1", "url": "http://dev:1", "source": "manual", "token": "its-own", "group": "Work", "last_seen": "2026-11-01T09:00:00Z"}]}`
	require.NoError(t, os.WriteFile(path, []byte(legacy), 0o600))

	s, err := newTrackedStore(path, logger, quartz.NewMock(t))
	require.NoError(t, err)
	instance, ok := s.get("dev:1")
	require.True(t, ok)
	assert.Equal(t, "its-own", instance.Token)
	assert.Equal(t, "Work", instance.Group)
	backup, err := os.ReadFile(path + ".bak")
	require.NoError(t, err)
	assert.Equal(t, legacy, string(backup), "the file as the hub found it")
	assertImported(t, path, legacy)
	info, err := os.Stat(filepath.Join(filepath.Dir(path), hubdb.FileName))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "it holds tokens")

	_, _ = s.update("dev:1", false, func(i *Instance) { i.Group = "Play" })
	require.NoError(t, s.close())

	again, err := newTrackedStore(path, logger, quartz.NewMock(t))
	require.NoError(t, err)
	defer func() { _ = again.close() }()
	instance, _ = again.get("dev:1")
	assert.Equal(t, "Play", instance.Group)
	assert.Equal(t, "its-own", instance.Token)
}

// A file of a newer hub stops the hub, as it was: taken for damaged, it
// would be set aside and the hub would start without its instances.
func TestStateFileOfANewerHub(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instances.json")
	newer := `{"version": 99, "instances": [{"id": "dev:1"}]}`
	require.NoError(t, os.WriteFile(path, []byte(newer), 0o600))
	_, err := New(Config{Token: "t", Secret: "s", StatePath: path})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "newer hub")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, newer, string(data), "left as it was")
	aside, err := filepath.Glob(path + ".corrupt-*")
	require.NoError(t, err)
	assert.Empty(t, aside)
}

// A file that doesn't parse, or has no version, is moved aside and the
// hub starts empty.
func TestStateFileDamaged(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	for name, content := range map[string]string{
		"no version":  `{"instances": [{"id": "dev:1"}]}`,
		"not json":    `{"version": 1, "instances": [`,
		"wrong shape": `{"version": 1, "instances": {}}`,
		// A hub of 2.2 or earlier wrote a bare array.
		"bare array": `[{"id": "dev:1"}]`,
	} {
		path := filepath.Join(t.TempDir(), "instances.json")
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		s, err := newTrackedStore(path, logger, quartz.NewMock(t))
		require.NoError(t, err, name)
		_, ok := s.get("dev:1")
		assert.False(t, ok, name)
		require.NoError(t, s.close())
		aside, err := filepath.Glob(path + ".corrupt-*")
		require.NoError(t, err)
		require.Len(t, aside, 1, name)
		data, err := os.ReadFile(aside[0])
		require.NoError(t, err)
		assert.Equal(t, content, string(data), name)
	}
}

// The database keeps where the hub last read an instance's summary; a hub
// that starts again follows it there first, not at a URL an event moved
// it to that never answered.
func TestStateKeepsTheConfirmedURL(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	path := filepath.Join(t.TempDir(), "instances.json")
	s, err := newTrackedStore(path, logger, quartz.NewMock(t))
	require.NoError(t, err)
	_, _ = s.update("dev:1", true, func(i *Instance) {
		i.URL = "http://dev:2"
		i.Source = SourceWebhook
		i.confirmedURL = "http://dev:1"
	})
	_, _ = s.update("dev:9", true, func(i *Instance) {
		i.URL = "http://dev:9"
		i.Source = SourceWebhook
	})
	require.NoError(t, s.close())

	again, err := newTrackedStore(path, logger, quartz.NewMock(t))
	require.NoError(t, err)
	defer func() { _ = again.close() }()
	instance, _ := again.get("dev:1")
	assert.Equal(t, "http://dev:1", instance.URL)
	assert.Equal(t, instanceapi.ConnectionConnecting, instance.Connection)
	instance, _ = again.get("dev:9")
	assert.Equal(t, "http://dev:9", instance.URL, "one kept by an earlier hub stays where it was")
}

// setFavorites keeps list as the store's favorites.
func setFavorites(t *testing.T, of storeOf, list []Favorite) {
	t.Helper()
	s := of.base()
	_, err := s.updateSettings(func(settings *hubSettings) error {
		settings.Favorites = list
		return nil
	})
	require.NoError(t, err)
}

// The database keeps the hub's settings next to the instances. A file of
// instances of a hub before it imports them; its favorites at the top
// level (a hub of 3.5 to 3.7) aren't read. One edited by hand with
// favorites the API refuses starts without them, and with its instances;
// one without favorites (a hub before 3.5) starts with none.
func TestStateKeepsTheSettings(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	path := filepath.Join(t.TempDir(), "instances.json")
	s, err := newTrackedStore(path, logger, quartz.NewMock(t))
	require.NoError(t, err)
	assert.Equal(t, []Favorite{}, s.getSettings().Favorites, "none in a new file")
	review := []Favorite{{ID: "a", Title: "Review", Text: "Review the diff."}}
	setFavorites(t, s, review)
	require.NoError(t, s.close())

	again, err := newTrackedStore(path, logger, quartz.NewMock(t))
	require.NoError(t, err)
	assert.Equal(t, review, again.getSettings().Favorites)
	require.NoError(t, again.close())

	for name, test := range map[string]struct {
		content   string
		favorites []Favorite
	}{
		"settings":     {`{"version": 1, "instances": [{"id": "dev:1", "url": "http://dev:1"}], "settings": {"favorites": [{"id": "c", "text": "New"}]}}`, []Favorite{{ID: "c", Text: "New"}}},
		"no favorites": {`{"version": 1, "instances": [{"id": "dev:1", "url": "http://dev:1"}], "settings": {"favorites": []}}`, []Favorite{}},
		// A hub of 3.5 to 3.7 kept them at the top level; no hub reads
		// them there now.
		"top level":   {`{"version": 1, "instances": [{"id": "dev:1", "url": "http://dev:1"}], "favorites": [{"id": "b", "text": "Old"}]}`, []Favorite{}},
		"refused":     {`{"version": 1, "instances": [{"id": "dev:1", "url": "http://dev:1"}], "settings": {"favorites": [{"id": "a b", "text": "x"}]}}`, []Favorite{}},
		"no settings": {`{"version": 1, "instances": [{"id": "dev:1", "url": "http://dev:1"}]}`, []Favorite{}},
	} {
		path := filepath.Join(t.TempDir(), "instances.json")
		require.NoError(t, os.WriteFile(path, []byte(test.content), 0o600))
		s, err := newTrackedStore(path, logger, quartz.NewMock(t))
		require.NoError(t, err, name)
		assert.Equal(t, test.favorites, s.getSettings().Favorites, name)
		_, ok := s.get("dev:1")
		assert.True(t, ok, "%s: its instances", name)
		require.NoError(t, s.close())
	}
}

// A change of the settings that fails changes nothing and tells no one;
// one that changes nothing tells no one either.
func TestUpdateSettings(t *testing.T) {
	s, err := newStore(nil, slog.New(slog.DiscardHandler), quartz.NewMock(t))
	require.NoError(t, err)
	_, _, events := s.subscribe()
	review := []Favorite{{ID: "a", Text: "Review the diff."}}
	setFavorites(t, s, review)
	event := <-events
	assert.Equal(t, storeEvent{Kind: eventSettings, Settings: hubSettings{Favorites: review}}, event)

	kept, err := s.updateSettings(func(settings *hubSettings) error {
		settings.Favorites = nil
		return errors.New("refused")
	})
	assert.EqualError(t, err, "refused")
	assert.Equal(t, review, kept.Favorites)
	setFavorites(t, s, slices.Clone(review))
	setFavorites(t, s, nil)
	event = <-events
	assert.Equal(t, storeEvent{Kind: eventSettings, Settings: hubSettings{Favorites: []Favorite{}}}, event, "the next event is the next change; none is []")
	assert.Equal(t, []Favorite{}, s.getSettings().Favorites)
}

func TestNormalizeFavorites(t *testing.T) {
	list, err := normalizeFavorites([]Favorite{{Text: "  indented\n  code  \n"}, {ID: "x_Y-9", Title: "\tA\n b ", Text: "y"}})
	require.NoError(t, err)
	assert.Len(t, list[0].ID, 16, "a new ID")
	assert.Equal(t, "  indented\n  code", list[0].Text, "the indent of its first line stays")
	assert.Equal(t, Favorite{ID: "x_Y-9", Title: "A b", Text: "y"}, list[1])
	list, err = normalizeFavorites(nil)
	require.NoError(t, err)
	assert.Equal(t, []Favorite{}, list)
}
