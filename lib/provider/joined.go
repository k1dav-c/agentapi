package provider

import (
	"github.com/coder/agentapi/lib/userconfig"
)

// The config file's settings that name the hub, as agentapi hub join
// writes them (the flags of agentapi server by name).
const (
	configHubURL    = "webhook-url"
	configHubSecret = "webhook-secret"
)

// JoinedHub is the hub a server takes model providers from: the one it
// was told to report to when it started (--webhook-url and
// --webhook-secret, their AGENTAPI_* variables or the config file), or
// the one agentapi hub join or leave wrote to the config file since.
//
// It is not the webhook's configuration, which PUT /webhook changes:
// any client of the API could otherwise point the providers' sync at a
// hub of its own, whose providers (a base URL, with the agent's prompts
// going there) the agent would then use, and keep using after a restart.
type JoinedHub struct {
	path                  string
	startURL, startSecret string
	// fileURL and fileSecret are what the file named at the start.
	fileURL, fileSecret string
}

// NewJoinedHub returns the hub of a server that started with url and
// secret as its webhook's, and reads the config file at path (none if
// empty) for a hub join or leave since.
func NewJoinedHub(path, url, secret string) *JoinedHub {
	j := &JoinedHub{path: path, startURL: url, startSecret: secret}
	j.fileURL, j.fileSecret, _ = j.file()
	return j
}

// Hub returns the hub's webhook URL and secret; an empty one is no hub.
func (j *JoinedHub) Hub() (url, secret string) {
	if url, secret, ok := j.file(); ok && (url != j.fileURL || secret != j.fileSecret) {
		// agentapi hub join or leave changed the file since the start.
		return url, secret
	}
	return j.startURL, j.startSecret
}

// file is the hub the config file names now; ok is false if it can't be
// read, which changes nothing.
func (j *JoinedHub) file() (url, secret string, ok bool) {
	if j.path == "" {
		return "", "", false
	}
	config, err := userconfig.Load(j.path)
	if err != nil {
		return "", "", false
	}
	url, _ = config[configHubURL].(string)
	secret, _ = config[configHubSecret].(string)
	return url, secret, true
}
