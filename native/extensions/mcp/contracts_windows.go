package mcp

import (
	"ai-org/native/internal/catalog"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"unicode/utf8"
)

type ToolContract struct {
	Name  string    `json:"name"`
	Input ToolInput `json:"inputSchema"`
	Hints ToolHints `json:"annotations"`
}
type ToolHints struct {
	ReadOnly    bool  `json:"readOnlyHint"`
	Destructive bool  `json:"destructiveHint"`
	Idempotent  *bool `json:"idempotentHint,omitempty"`
	OpenWorld   bool  `json:"openWorldHint"`
}
type ToolInput struct {
	Type       string               `json:"type"`
	Properties map[string]ToolField `json:"properties"`
	Required   []string             `json:"required"`
	Additional bool                 `json:"additionalProperties"`
}
type ToolField struct {
	Type    string `json:"type"`
	Default any    `json:"default,omitempty"`
}

func contract(name string, hints ToolHints, required ...string) ToolContract {
	input := ToolInput{Type: "object", Properties: map[string]ToolField{}, Required: append([]string{"project_id"}, required...)}
	for _, key := range input.Required {
		input.Properties[key] = ToolField{Type: "string"}
	}
	switch name {
	case "register_case":
		input.Properties["acceptance"] = ToolField{"string", ""}
	case "request_research":
		input.Properties["profile"] = ToolField{"string", "claude"}
	case "get_artifact":
		input.Properties["offset"] = ToolField{"integer", 0}
	}
	return ToolContract{name, input, hints}
}

// ToolContracts describes the default non-PC tools. The offline dispatcher
// rejects extra properties even when the legacy SDK silently ignores them.
func ToolContracts() []ToolContract {
	yes, no := true, false
	read := ToolHints{ReadOnly: true}
	write := ToolHints{Idempotent: &yes}
	return []ToolContract{
		contract("register_case", write, "title", "objective", "request_key"),
		contract("confirm_case", write, "draft_id"),
		contract("list_cases", read),
		contract("get_registration", read, "draft_id"),
		contract("get_progress", read, "case_id"),
		contract("request_research", ToolHints{Idempotent: &yes, OpenWorld: true}, "case_id", "task", "request_key"),
		contract("get_job", read, "job_id"),
		contract("list_artifacts", read, "case_id"),
		contract("get_artifact", read, "artifact_id"),
		contract("pause_case", write, "case_id"),
		contract("resume_case", ToolHints{Idempotent: &no}, "case_id", "request_id", "direction"),
	}
}

// CallTool never reads a principal, local settings or paths from the arguments.
func (q ResearchQueue) CallTool(ctx context.Context, p Principal, name string, raw json.RawMessage) (json.RawMessage, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	for _, tool := range ToolContracts() {
		if name != tool.Name {
			continue
		}
		if len(raw) > 65536 || !utf8.Valid(raw) || !catalog.ValidJSONEscapes(raw) {
			return nil, ErrArguments
		}
		if tool.Hints.ReadOnly {
			return q.Service.CallRead(ctx, p, name, raw)
		}
		a, e := tool.decodeWrite(raw)
		if e != nil {
			return nil, e
		}
		value, e := q.mutate(ctx, p, name, a)
		if e != nil {
			return nil, e
		}
		b, e := json.Marshal(value)
		if e != nil {
			return nil, ErrOperation
		}
		return b, nil
	}
	return nil, ErrArguments
}
func (t ToolContract) decodeWrite(raw []byte) (map[string]string, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if v, e := d.Token(); e != nil || v != json.Delim('{') {
		return nil, ErrArguments
	}
	a := map[string]string{}
	for d.More() {
		if e := t.field(d, a); e != nil {
			return nil, e
		}
	}
	if v, e := d.Token(); e != nil || v != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return nil, ErrArguments
	}
	for k, field := range t.Input.Properties {
		if _, found := a[k]; found {
			continue
		}
		v, ok := field.Default.(string)
		if !ok {
			return nil, ErrArguments
		}
		a[k] = v
	}
	return a, nil
}
func (t ToolContract) field(d *json.Decoder, a map[string]string) error {
	token, e := d.Token()
	k, ok := token.(string)
	_, duplicate := a[k]
	if e != nil || !ok || duplicate || t.Input.Properties[k].Type != "string" {
		return ErrArguments
	}
	token, e = d.Token()
	v, ok := token.(string)
	if e != nil || !ok {
		return ErrArguments
	}
	a[k] = v
	return nil
}
func (q ResearchQueue) mutate(ctx context.Context, p Principal, name string, a map[string]string) (any, error) {
	project := a["project_id"]
	switch name {
	case "register_case":
		return q.Service.Register(ctx, p, project, RegisterInput{a["title"], a["objective"], a["acceptance"], a["request_key"]})
	case "confirm_case":
		return q.Service.Confirm(ctx, p, project, a["draft_id"])
	case "request_research":
		return q.Request(ctx, p, project, ResearchInput{a["case_id"], a["profile"], a["request_key"], a["task"]})
	case "pause_case":
		return q.Service.Pause(ctx, p, project, a["case_id"])
	case "resume_case":
		return q.Service.Resume(ctx, p, project, a["case_id"], a["request_id"], a["direction"])
	default:
		return nil, ErrArguments
	}
}
