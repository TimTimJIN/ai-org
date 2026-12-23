package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"
)

var (
	ErrArguments = errors.New("invalid lookup arguments")
	ErrDenied    = errors.New("Access denied")
	ErrOperation = errors.New("Operation failed. Check the project, identifiers and current state; contact the local operator if needed.")
)

// Never decode a
// principal from the request. Reject ambiguous JSON rather than using last-key wins.
func readArguments(raw []byte, key string) (string, string, int64, error) {
	if len(raw) > 4096 || !utf8.Valid(raw) {
		return "", "", 0, ErrArguments
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return "", "", 0, ErrArguments
	}
	args := map[string]string{}
	for d.More() {
		if err := readField(d, key, args); err != nil {
			return "", "", 0, err
		}
	}
	var offset int64
	if rawOffset, ok := args["offset"]; ok {
		n, err := json.Number(rawOffset).Int64()
		if err != nil {
			return "", "", 0, ErrArguments
		}
		offset = n
		delete(args, "offset")
	}
	want := 2
	if key == "" {
		want = 1
	}
	if t, e := d.Token(); e != nil || t != json.Delim('}') || len(args) != want {
		return "", "", 0, ErrArguments
	}
	if _, e := d.Token(); e != io.EOF {
		return "", "", 0, ErrArguments
	}
	return args["project_id"], args[key], offset, nil
}

func readField(d *json.Decoder, key string, args map[string]string) error {
	t, e := d.Token()
	k, ok := t.(string)
	_, duplicate := args[k]
	if e != nil || !ok || duplicate || k == "" {
		return ErrArguments
	}
	v, e := d.Token()
	if k == "offset" && key == "artifact_id" {
		n, ok := v.(json.Number)
		if e != nil || !ok {
			return ErrArguments
		}
		args[k] = string(n)
		return nil
	}
	if k != "project_id" && k != key {
		return ErrArguments
	}
	text, ok := v.(string)
	if e != nil || !ok {
		return ErrArguments
	}
	args[k] = text
	return nil
}

// CallRead handles the two local migration probes. The caller supplies the
// verified principal. A result is released only after the journal commits.
func (s Store) CallRead(ctx context.Context, p Principal, action string, raw []byte) (json.RawMessage, error) {
	key := "job_id"
	switch action {
	case "get_registration":
		key = "draft_id"
	case "get_job":
	default:
		return nil, ErrArguments
	}
	project, id, _, e := readArguments(raw, key)
	if e != nil {
		return nil, e
	}
	var value any
	if action == "get_job" {
		value, e = s.AuditedJob(ctx, p, project, id)
	} else {
		value, e = s.AuditedRegistration(ctx, p, project, id)
	}
	return encodeResponse(ctx, s, p, project, action, value, e)
}

func encodeResponse(ctx context.Context, s Store, p Principal, project, action string, value any, e error) (json.RawMessage, error) {
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if e == ErrUnavailable && !s.actionAllowed(p, project, action) {
			return nil, ErrDenied
		}
		return nil, ErrOperation
	}
	b, e := json.Marshal(value)
	if e != nil {
		return nil, ErrOperation
	}
	return b, nil
}
