package main

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"encoding/json"
)

// Exercise the ordinary pause and resume API only on the disposable case.
func prepareSyntheticCase(cases, id string) {
	s, e := casestore.Open(cases, id)
	if e != nil {
		panic(e)
	}
	defer s.Close()
	m := editing.New(s)
	raw, e := m.RequestPause()
	if e != nil {
		panic(e)
	}
	var pause struct {
		ID string `json:"request_id"`
	}
	if json.Unmarshal(raw, &pause) != nil || pause.ID == "" {
		panic("missing request")
	}
	if _, e = m.Resume(pause.ID, "synthetic"); e != nil {
		panic(e)
	}
}
