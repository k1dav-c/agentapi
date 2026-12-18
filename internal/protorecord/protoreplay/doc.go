// Package protoreplay plays a protorecord fixture back to a native adapter
// without the CLI: a fake process writes what the CLI wrote, and checks
// that what the adapter writes matches what it wrote when the fixture was
// recorded. The calls the recorder made on the adapter (start, turns,
// answers, interrupts, settings, close) are made again at the same points.
// Then a test asserts on what the adapter reported to its Sink.
//
// Tolerances: IDs (fields named id, *_id, *Id, uuid, and UUIDs anywhere)
// are bound from the recording's to the replay's the first time they are
// seen and must map the same way after; the CLI's lines get the adapter's
// own back. Times (timestamp, *_at, *At) aren't compared. The adapter may
// write lines in another order than recorded (requests it sends from
// another goroutine); every one must still match a recorded line, and every
// recorded line one it wrote. Lines written after the adapter closed stdin
// are not compared, as they never reached the CLI.
package protoreplay
