// Package casestore reads and writes the editing records of one ai-org case on the local
// Windows PC (P1-45). It is the production file boundary for the native tools.
//
// A Store is bound to one case folder: <casesDir>\case-<32 lowercase hex>. casesDir is a
// trusted absolute path. The case folder must be a real directory directly under it (no
// reparse point) whose TASK.json carries the same id. Only these entries under
// <case>\.editing are reachable:
//
//	owner.json, work-control.json  Read, Create (never overwrites), Replace, Remove
//	gate                           WithLock (an exclusive lock on its first byte, the same
//	                               region the Python hub locks with msvcrt.locking)
//
// Every record is opened through a Windows handle and checked before any byte is used:
// it must be a regular file with one link and no reparse point, and the handle's final
// path must be exactly the expected path. While a Store is open it holds the case folder
// and .editing open without delete sharing, so neither can be renamed or swapped. Records
// are limited to MaxBytes; writes go to a new temporary file that is published by a
// handle-relative rename, so a failed write leaves the original record unchanged.
//
// Read, Create, Replace and Remove do not take the gate themselves. Callers that change
// records hold WithLock around the read-modify-write, as the Python hub does.
package casestore

import "errors"

// MaxBytes is the size limit of a record, shared with the Python hub (MAX_BYTES).
const MaxBytes = 200000

var (
	// ErrBusy: another process holds the gate.
	ErrBusy = errors.New("casestore: the case is being edited by another process")
	// ErrUnsafe: a path left the case boundary, or a record is a link, a reparse point,
	// a directory, or was replaced while it was being opened.
	ErrUnsafe = errors.New("casestore: unsafe case path")
	// ErrTooLarge: a record exceeds MaxBytes.
	ErrTooLarge = errors.New("casestore: record exceeds 200000 bytes")
	// ErrName: the name is not one of the editing records.
	ErrName = errors.New("casestore: not an editing record name")
	// ErrCase: the case folder or its TASK.json does not match the requested case.
	ErrCase = errors.New("casestore: not a valid case")
)

// records are the only names Read, Create, Replace and Remove accept.
var records = map[string]bool{"owner.json": true, "work-control.json": true}
