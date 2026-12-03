//go:build !linux

package main

// configureRenderer leaves rendering to MyGo's native GPU backend on macOS
// and Windows.
func configureRenderer() {}
