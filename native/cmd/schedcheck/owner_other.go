//go:build !windows

package main

// The native case store is only available on Windows.
var codexOwner = func(data, id string) bool { return false }
