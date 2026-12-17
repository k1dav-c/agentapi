package hub

import (
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
)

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

// The database keeps the hub's settings next to the instances.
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
