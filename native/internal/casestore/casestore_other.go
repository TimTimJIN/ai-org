//go:build !windows

package casestore

import "errors"

// Store is only implemented on Windows, where ai-org runs.
type Store struct{}

var errPlatform = errors.New("casestore: only Windows is supported")

func Open(casesDir, caseID string) (*Store, error)      { return nil, errPlatform }
func (s *Store) Close() error                           { return errPlatform }
func (s *Store) Read(name string) ([]byte, error)       { return nil, errPlatform }
func (s *Store) Create(name string, data []byte) error  { return errPlatform }
func (s *Store) Replace(name string, data []byte) error { return errPlatform }
func (s *Store) Remove(name string) error               { return errPlatform }
func (s *Store) WithLock(fn func() error) error         { return errPlatform }
