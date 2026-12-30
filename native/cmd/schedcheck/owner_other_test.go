//go:build !windows

package main

import "testing"

// Exercise ledger writes without a Windows case store.
func prepareOwner(t *testing.T, data string) {
	old := codexOwner
	t.Cleanup(func() { codexOwner = old })
	codexOwner = func(root, key string) bool { return data == root && key == id }
}
