//go:build !windows

package main

func prepareSyntheticCase(string, string) { panic("Windows required") }
