// Package nativetest has test doubles for lib/native and its users.
//
//   - [Adapter] is a scriptable native.Adapter that records the turns,
//     steers, interrupts, responses and settings it gets; [Factory] makes
//     them and keeps each one, and [ProviderAdapter] adds
//     native.ProviderRunner.
//   - [Sink] records what an adapter reports and checks the Sink
//     contract: calls that overlap fail the test, and CheckUnlocked
//     checks that the adapter holds none of its locks while it calls.
//   - [ProviderProxy] stands in for the provider proxy, and [Log]
//     captures log lines.
//
// lib/native, the adapters, lib/httpapi, lib/hub, cmd/server and
// internal/protorecord/protoreplay use it in tests.
package nativetest
