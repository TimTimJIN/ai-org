package casestore

import (
	"errors"
	"io"
)

// CreatePCOutput accepts only fixed operation/job names, never overwrites,
// and keeps the larger artifact limit separate from editing records.
func (s *Store) CreatePCOutput(name string, body []byte) error {
	if len(body) == 0 || len(body) > 8<<20 {
		return errors.New("invalid PC artifact size")
	}
	if err := s.begin(); err != nil {
		return err
	}
	defer s.end()
	return s.publishWith(name, opPCOutput, false, func(w io.Writer) error {
		n, err := w.Write(body)
		if err == nil && n != len(body) {
			return io.ErrShortWrite
		}
		return err
	})
}
