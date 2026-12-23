package main

import (
	"bytes"
	"encoding/json"
	"io"
)

// Preserve the exact JSON representation for subsequent delta checks.
// Both artifacts share one audit and one observation time.
type artifacts struct{ ReportJSON, HTML string }

func combined(out io.Writer, r report) error {
	var raw, page bytes.Buffer
	if err := json.NewEncoder(&raw).Encode(r); err != nil {
		return err
	}
	if err := dashboard(&page, r); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(artifacts{raw.String(), page.String()})
}
