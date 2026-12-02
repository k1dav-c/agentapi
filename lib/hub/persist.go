package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/coder/agentapi/lib/jsonstate"
)

// persistInterval is how long the hub gathers changes before it writes a
// file: a summary stream that changes many times a second costs one write,
// not one per change.
const persistInterval = time.Second

// The policies of the hub's files (jsonstate.Load): what each does when it
// doesn't parse or is of another version.
var (
	// instances.json: moved aside, the hub starts empty (joined instances
	// come back with their next heartbeat); one of a newer hub stops the
	// hub instead, rather than lose its instances.
	instancesPolicy = jsonstate.Options{Version: stateVersion, NewerFails: true, Program: "hub", OnDamaged: jsonstate.Aside, KeepBak: true}
	// activity.json: statistics, not what the hub needs to run; moved
	// aside, of a newer hub too, and the hub starts a new one.
	activityPolicy = jsonstate.Options{Version: activityVersion, OnDamaged: jsonstate.Aside, KeepBak: true}
	// instances.deliveries.json: dropped; it holds nothing the hub can't
	// lose but copies it would refuse.
	deliveriesPolicy = jsonstate.Options{Version: deliveriesVersion, Unversioned: true, OnDamaged: jsonstate.Drop}
	// openrouter.json: ignored until the next refresh replaces it.
	openRouterPolicy = jsonstate.Options{Version: priceCacheFormat, Unversioned: true, OnDamaged: jsonstate.Drop}
	// push.json and providers.json: the hub doesn't start rather than
	// lose its VAPID key, which every device subscribed with, or the
	// providers' keys. A file written before they had a version reads as
	// version 1.
	pushPolicy      = jsonstate.Options{Version: pushVersion, Unversioned: true, Program: "hub"}
	providersPolicy = jsonstate.Options{Version: providersVersion, Unversioned: true, Program: "hub"}
)

// stateVersion is the version of the file of instances this hub writes.
const stateVersion = 1

// stateFile is the file of instances, and of the hub's settings.
type stateFile struct {
	Version   int              `json:"version"`
	Instances []storedInstance `json:"instances"`
	// Settings are the hub's settings, since 3.8. A new field rather than
	// a new version: a hub that doesn't know a version refuses to start.
	Settings *hubSettings `json:"settings,omitempty"`
}

// newerStateError is a file a newer hub wrote, which this one doesn't read
// rather than take for damaged and start without its instances.
type newerStateError struct {
	path    string
	version int
}

func (e newerStateError) Error() string {
	return fmt.Sprintf("%s is of a newer hub (file version %d; this hub reads %d): run that hub, or start from %s.bak", e.path, e.version, stateVersion, e.path)
}

// encodeState is the file of instances, with the settings.
func encodeState(stored []storedInstance, settings hubSettings) ([]byte, error) {
	if stored == nil {
		stored = []storedInstance{}
	}
	settings = settings.clone()
	return json.MarshalIndent(stateFile{Version: stateVersion, Instances: stored, Settings: &settings}, "", "  ")
}

// readState returns the file kept in path, and keeps a copy of the
// file as it was in path.bak (instancesPolicy).
func readState(path string, logger *slog.Logger) (stateFile, error) {
	var file stateFile
	res, err := jsonstate.Load(path, &file, instancesPolicy)
	var version *jsonstate.VersionError
	if errors.As(err, &version) && version.Newer() {
		return stateFile{}, newerStateError{path: path, version: version.Version}
	}
	if err != nil {
		return stateFile{}, err
	}
	if res.Damaged != nil {
		logger.Warn("The hub's file of instances doesn't parse; moved it aside and starting empty. "+
			"Lost: the instances added by hand, with their tokens, every instance's group, pin and mute, and the favorites; joined instances come back with their next heartbeat. "+
			"The file as an earlier start of the hub found it is in the .bak next to it",
			"file", path, "moved_to", res.MovedTo, "error", res.Damaged)
	}
	if res.BakErr != nil {
		logger.Warn("Failed to keep a copy of the hub's file of instances", "file", path+".bak", "error", res.BakErr)
	}
	return file, nil
}
