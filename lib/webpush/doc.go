// Package webpush sends Web Push messages (RFC 8030) to a browser's push
// subscription, with the standard library only. The payload is encrypted
// to the browser ([Encrypt], RFC 8291 aes128gcm, checked against the RFC's
// example), and the sender is identified by a VAPID key and its ES256 token
// (RFC 8292). The push service relays the message without reading it.
//
// [Subscription.Validate] checks what a page sends. [Sender.Send] posts a
// [Message] and returns [ErrGone] for a subscription that ended (404, 410)
// and a [StatusError] for another refusal. A Sender keeps a VAPID token per
// push service until an hour before it expires; its lock guards that cache.
// [Decrypt] is the browser's side, for tests.
//
// lib/hub uses it for the hub's push notifications (push*.go there).
package webpush
