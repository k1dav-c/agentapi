package native

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// IDPrefix returns a prefix for the IDs of the messages and requests an
// adapter makes: the agent's name and a random part, so that they don't
// repeat those of an earlier adapter of the same Factory (see Sink).
// Clients and the state database take the IDs as they are.
func IDPrefix(agent string) string {
	var nonce [4]byte
	_, _ = rand.Read(nonce[:])
	return agent + "-" + hex.EncodeToString(nonce[:])
}

// UnixMilli is the time of a protocol's Unix milliseconds, or zero for
// none.
func UnixMilli(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}
