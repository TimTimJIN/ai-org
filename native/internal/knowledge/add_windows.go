package knowledge

import (
	"ai-org/native/internal/casestore"
	"bytes"
	"encoding/json"
	"time"
)

func parseFiles(files map[string][]byte) ([]Record, error) {
	records := make([]Record, 0, len(files))
	for name, b := range files {
		r, e := Parse(b)
		if e != nil || r.ID()+".json" != name {
			return nil, ErrRecord
		}
		records = append(records, r)
	}
	return ordered(records), nil
}

func Records(path string) ([]Record, error) {
	files, e := casestore.KnowledgeFiles(path, nil)
	if e != nil {
		return nil, e
	}
	return parseFiles(files)
}

func (r Record) checkLinks(records []Record) error {
	known := map[string]Record{}
	old := r.text("supersedes")
	for _, v := range records {
		if v.ID() == r.ID() {
			return ErrRecord
		}
		if old != "" && v.text("supersedes") == old {
			return ErrRecord
		}
		if v.Case() == r.Case() {
			known[v.ID()] = v
		}
	}
	if r.values["supersedes"] != nil && known[old].text("kind") != r.text("kind") {
		return ErrRecord
	}
	refs, e := r.refs()
	if e != nil {
		return e
	}
	for _, id := range refs {
		if _, ok := known[id]; !ok {
			return ErrRecord
		}
	}
	return nil
}

func (r *Record) put(key, value string) {
	if r.values[key] == nil {
		r.keys = append(r.keys, key)
	}
	r.values[key] = json.RawMessage(quote(value))
}

func (r Record) stamp(now time.Time) (Record, []byte, error) {
	status := "recorded"
	if r.text("kind") == "proposal" {
		status = "proposed"
	}
	r.put("status", status)
	r.put("recorded_at", now.UTC().Format("2006-01-02T15:04:05.000000+00:00"))
	r.put("trust", "unverified")
	r.put("sensitivity", r.sensitivity())
	// Check the final record as well, so the next read cannot be poisoned by
	// the metadata pushing a previously valid input over the record limit.
	if e := r.validate(); e != nil {
		return Record{}, nil, e
	}
	var b bytes.Buffer
	if e := json.Indent(&b, []byte(r.serialized(nil)), "", "  "); e != nil {
		return Record{}, nil, e
	}
	return r, bytes.ReplaceAll(b.Bytes(), []byte("\n"), []byte("\r\n")), nil
}

// Add never overwrites an existing ID. The caller supplies an existing
// knowledge root, not a user-controlled path from the record.
func Add(path string, raw []byte) (Record, error) {
	r, e := Parse(raw)
	if e != nil {
		return Record{}, e
	}
	var saved Record
	_, e = casestore.KnowledgeFiles(path, func(files map[string][]byte) (string, []byte, error) {
		records, e := parseFiles(files)
		if e != nil {
			return "", nil, e
		}
		if e = r.checkLinks(records); e != nil {
			return "", nil, e
		}
		var b []byte
		saved, b, e = r.stamp(time.Now())
		return saved.ID() + ".json", b, e
	})
	if e != nil {
		return Record{}, e
	}
	return saved, nil
}
