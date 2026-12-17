package instanceapi

// MinSupportedVersion is the oldest Tendyard release a hub, its launchers
// and agentapi hub join support as a peer: the compatibility code for
// older ones is gone, so an instance older than it may not work with them.
// The hub's page marks such an instance unsupported (lib/hub's HubLimits
// carry it to the page).
const MinSupportedVersion = "5.20.0"
