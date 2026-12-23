package autopilot

// Apply the same duplicate and alias checks to CLI input, saved boards
// and nested records. Decode into a fresh value to avoid retaining omitted
// fields when the caller reuses a target after a failed read.
func decodeCheckpoint[T any](raw []byte, dst *T) error {
	var fresh T
	if !uniqueObject(raw) || decode(raw, &fresh) != nil {
		return invalid
	}
	*dst = fresh
	return nil
}

func (b *Board) UnmarshalJSON(raw []byte) error {
	type plain Board
	return decodeCheckpoint(raw, (*plain)(b))
}

func (w *Work) UnmarshalJSON(raw []byte) error {
	type plain Work
	return decodeCheckpoint(raw, (*plain)(w))
}

func (r *Resolution) UnmarshalJSON(raw []byte) error {
	type plain Resolution
	return decodeCheckpoint(raw, (*plain)(r))
}
