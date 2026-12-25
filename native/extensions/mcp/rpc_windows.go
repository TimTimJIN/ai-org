package mcp

import (
	"ai-org/native/internal/catalog"
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"unicode/utf8"
)

// OfflineSession handles one JSON-RPC message at a time, without a transport.
// Construct a separate session per verified caller.
type OfflineSession struct {
	gate      chan struct{}
	queue     ResearchQueue
	caller    Principal
	phase     int
	stateless bool
	remote    *Remote
}

func (q ResearchQueue) OfflineSession(p Principal) *OfflineSession {
	p.Scopes = append([]string(nil), p.Scopes...)
	return &OfflineSession{gate: make(chan struct{}, 1), queue: q, caller: p}
}

type fields map[string]json.RawMessage

// Called only on complete JSON values validated by Handle.
func object(raw []byte, allowed ...string) fields {
	d := json.NewDecoder(bytes.NewReader(raw))
	if v, e := d.Token(); e != nil || v != json.Delim('{') {
		return nil
	}
	out := fields{}
	for d.More() {
		token, e := d.Token()
		key, ok := token.(string)
		if e != nil || !ok || out[key] != nil {
			return nil
		}
		if len(allowed) > 0 && !knownField(key, allowed) {
			return nil
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil
		}
		out[key] = value
	}
	return out
}
func knownField(key string, allowed []string) bool {
	for _, k := range allowed {
		if key == k {
			return true
		}
	}
	return false
}
func (f fields) str(key string) string {
	var v string
	if json.Unmarshal(f[key], &v) != nil {
		return ""
	}
	return v
}
func validID(id json.RawMessage) bool {
	if len(id) == 0 {
		return false
	}
	if id[0] == '"' {
		return true
	}
	_, e := strconv.ParseInt(string(id), 10, 64)
	return e == nil
}
func rpcReply(id json.RawMessage, result any, code int) []byte {
	r := map[string]any{"jsonrpc": "2.0", "id": id}
	if code != 0 {
		msg := map[int]string{-32700: "Parse error", -32600: "Invalid Request", -32601: "Method not found", -32602: "Invalid params", -32603: "Internal error", -32002: "Not initialized"}
		r["error"] = map[string]any{"code": code, "message": msg[code]}
	} else {
		r["result"] = result
	}
	b, _ := json.Marshal(r)
	return b
}

// Handle returns nil for notifications. Requests without IDs never dispatch tools.
func (s *OfflineSession) Handle(ctx context.Context, raw []byte) []byte {
	if len(raw) > rpcLimit || !utf8.Valid(raw) || !json.Valid(raw) || !catalog.ValidJSONEscapes(raw) {
		return rpcReply(nil, nil, -32700)
	}
	f := object(raw, "jsonrpc", "id", "method", "params")
	method := f.str("method")
	if f.str("jsonrpc") != "2.0" || method == "" {
		return rpcReply(nil, nil, -32600)
	}
	id := f["id"]
	if id != nil && !validID(id) {
		return rpcReply(nil, nil, -32600)
	}
	return s.dispatch(ctx, id, method, f["params"])
}

func (s *OfflineSession) dispatch(ctx context.Context, id json.RawMessage, method string, params []byte) []byte {
	if s.gate == nil {
		if id == nil {
			return nil
		}
		return rpcReply(id, nil, -32603)
	}
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	case <-ctx.Done():
		if id == nil {
			return nil
		}
		return rpcReply(id, nil, -32603)
	}
	if id == nil {
		if method == "notifications/initialized" && s.phase == 1 && ctx.Err() == nil && emptyParams(params) {
			s.phase = 2
		}
		return nil
	}

	if ctx.Err() != nil {
		return rpcReply(id, nil, -32603)
	}
	return s.request(ctx, id, method, params)
}
func emptyParams(raw []byte) bool {
	if raw == nil {
		return true
	}
	f := object(raw, "_meta")
	return f != nil && (f["_meta"] == nil || object(f["_meta"]) != nil)
}
func (s *OfflineSession) request(ctx context.Context, id json.RawMessage, method string, params []byte) []byte {
	if s.remote != nil {
		return s.remote.request(ctx, s.caller, id, method, params)
	}
	switch method {
	case "ping":
		if !emptyParams(params) {
			return rpcReply(id, nil, -32602)
		}
		return rpcReply(id, struct{}{}, 0)
	case "initialize":
		return s.initialize(id, params)
	}
	if !s.stateless && s.phase != 2 {
		return rpcReply(id, nil, -32002)
	}
	switch method {
	case "tools/list":
		if !emptyParams(params) {
			return rpcReply(id, nil, -32602)
		}
		return rpcReply(id, map[string]any{"tools": ToolContracts()}, 0)
	case "tools/call":
		return s.call(ctx, id, params)
	}
	return rpcReply(id, nil, -32601)
}
func (s *OfflineSession) initialize(id json.RawMessage, params []byte) []byte {
	f := object(params, "protocolVersion", "capabilities", "clientInfo", "_meta")
	client := object(f["clientInfo"])
	if f["_meta"] != nil && object(f["_meta"]) == nil {
		return rpcReply(id, nil, -32602)
	}
	if s.phase != 0 || f.str("protocolVersion") == "" || object(f["capabilities"]) == nil || client.str("name") == "" || client.str("version") == "" {
		return rpcReply(id, nil, -32602)
	}
	s.phase = 1
	return rpcReply(id, map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": struct{}{}}, "serverInfo": map[string]string{"name": "ai-org-offline", "version": "0.1"}}, 0)
}
func (s *OfflineSession) call(ctx context.Context, id json.RawMessage, params []byte) []byte {
	f := object(params, "name", "arguments", "_meta")
	if f == nil || f["_meta"] != nil && object(f["_meta"]) == nil {
		return rpcReply(id, nil, -32602)
	}
	raw, e := s.queue.CallTool(ctx, s.caller, f.str("name"), f["arguments"])
	if e == ErrArguments {
		return rpcReply(id, nil, -32602)
	}
	if e != nil && ctx.Err() != nil {
		return rpcReply(id, nil, -32603)
	}
	text := string(raw)
	result := map[string]any{}
	if e != nil {
		text = "Operation failed"
		result["isError"] = true
	} else {
		result["structuredContent"] = raw
	}
	result["content"] = []map[string]string{{"type": "text", "text": text}}
	return rpcReply(id, result, 0)
}
