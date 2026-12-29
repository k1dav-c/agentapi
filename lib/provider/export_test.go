package provider

import (
	"encoding/base64"
	"time"

	"github.com/coder/agentapi/lib/hubsync"
)

// SetNow sets the clock of s's model lists.
func (s *Source) SetNow(now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// OpenRaw decrypts data, what Seal sealed decoded from base64, into its
// JSON.
func OpenRaw(secret string, data []byte) ([]byte, error) {
	return hubsync.Open(secret, sealInfo, base64.StdEncoding.EncodeToString(data))
}
