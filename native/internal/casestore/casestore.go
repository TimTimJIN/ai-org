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
// The audit history (recovery records), the role plan (ROLES.json) and the review copies
// and notes under <case>\reviews are reachable too; see locate for the exact table.
// OpenSource opens a case file chosen for a review copy, read-only and without write
// sharing, after the same handle checks.
//
// Read, Create, Replace and Remove do not take the gate themselves. Callers that change
// records hold WithLock around the read-modify-write, as the Python hub does.
package casestore

import (
	"errors"
	"fmt"
	"regexp"
)

// MaxBytes is the size limit of a record, shared with the Python hub (MAX_BYTES).
const MaxBytes = 200000

var (
	researchOutput = regexp.MustCompile("^outputs/research-[0-9a-f]{32}[.]md$")
	researchRecord = regexp.MustCompile("^relay/[0-9a-f]{32}-(draft|review|attempt)-[1-9][0-9]?[.]md$")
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

const (
	opRead = iota
	opPCOutput
	opCreate
	opReplace
	opRemove
	opStream // CreateStream: a review copy, not limited to MaxBytes
	opOpen   // OpenRecord: read a review copy, not limited to MaxBytes
)

var (
	pcOutput       = regexp.MustCompile("^outputs/((codex|claude_code|claude_app|gemini_app)-[0-9a-f]{32}[.]md|excel-[0-9a-f]{32}[.]xlsx|powerpoint-[0-9a-f]{32}[.]pptx|browser-[0-9a-f]{32}[.]txt)$")
	feedbackName   = regexp.MustCompile(`^feedback/(applied/)?[0-9a-f]{32}\.json$`)
	recoveryName   = regexp.MustCompile(`\Arecovery-[0-9a-f]{32}\.json\z`)
	reviewCopyName = regexp.MustCompile(`\Areviews/[0-9a-f]{32}\.zip\z`)
	reviewNoteName = regexp.MustCompile(`\Areviews/[0-9a-f]{32}-[0-9a-f]{32}\.json\z`)
)

// locate maps a record name to its folder and base name, and refuses names and
// operations outside this table:
//
//	owner.json, work-control.json      .editing  Read, Create, Replace, Remove
//	recovery-<32 hex>.json             .editing  Read, Create (audit history, never changed)
//	STATUS.md                          case      Replace (existing status)
//	ROLES.json                         case      Read, Replace (the role plan)
//	branches.json                      case      Read, Create, Replace (child working copies)
//	reviews/<32 hex>.zip               reviews   CreateStream, OpenRecord (review copy)
//	reviews/<32 hex>-<32 hex>.json     reviews   Read, Create (review note)
func locate(name string, op int) (dir, base string, err error) {
	switch {
	case name == "relay/RUNNING" || name == "relay/PENDING":
		if allows(op, opRead, opCreate, opRemove) {
			return "relay", name[6:], nil
		}
	case name == "relay/STOP":
		if allows(op, opRead) {
			return "relay", "STOP", nil
		}
	case researchRecord.MatchString(name):
		if allows(op, opCreate, opRead) {
			return "relay", name[6:], nil
		}
	case researchOutput.MatchString(name):
		if allows(op, opCreate, opRead, opPCOutput) {
			return "outputs", name[8:], nil
		}
	case name == "owner.json" || name == "work-control.json":
		if allows(op, opRead, opCreate, opReplace, opRemove) {
			return ".editing", name, nil
		}
	case feedbackName.MatchString(name):
		if allows(op, opRead, opCreate) {
			if len(name) == len("feedback/")+37 {
				return "feedback", name[len("feedback/"):], nil
			}
			return `feedback\applied`, name[len("feedback/applied/"):], nil
		}
	case recoveryName.MatchString(name):
		if allows(op, opRead, opCreate) {
			return ".editing", name, nil
		}
	case reviewCopyName.MatchString(name):
		if allows(op, opStream, opOpen) {
			return "reviews", name[len("reviews/"):], nil
		}
	case reviewNoteName.MatchString(name):
		if allows(op, opRead, opCreate) {
			return "reviews", name[len("reviews/"):], nil
		}
	}
	return locateCaseFile(name, op)
}
func locateCaseFile(name string, op int) (string, string, error) {
	if op == opPCOutput && pcOutput.MatchString(name) {
		return "outputs", name[8:], nil
	}
	switch name {
	case "STATUS.md":
		if op == opReplace {
			return "", name, nil
		}
	case "branches.json":
		if allows(op, opRead, opCreate, opReplace) {
			return "", name, nil
		}
	case "ROLES.json":
		if allows(op, opRead, opReplace) {
			return "", name, nil
		}
	}
	return "", "", fmt.Errorf("%w: %q", ErrName, name)
}

func allows(op int, ops ...int) bool {
	for _, o := range ops {
		if o == op {
			return true
		}
	}
	return false
}
