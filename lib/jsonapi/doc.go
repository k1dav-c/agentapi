// Package jsonapi is the JSON plumbing that the hub (lib/hub and its
// subpackages) and its clients share, with the standard library only.
//
//   - [Read] decodes a request body of at most [MaxBody] (1 MiB), or
//     answers 400. [ReadLimit] decodes the first value of a body of at most
//     the caller's limit and answers nothing, for the hub's signed routes.
//   - [Write] answers a value with a status.
//   - [Error] is a refusal with its HTTP status and a code clients tell
//     apart ([Errorf]). [WriteError] answers it as [ErrorBody],
//     {"code", "message", "error"}, where error repeats message (the shape
//     the hub answered before it had codes); anything else is a 500.
//     [WriteStatus] answers a status with its own code ([StatusCode], such
//     as not_found).
//   - [ReadError] reads the code and message of an error answer, for the
//     hub's clients.
//
// Every error the hub answers has the ErrorBody shape.
package jsonapi
