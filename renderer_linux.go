//go:build linux

package main

import (
	"log"
	"os"
	"path/filepath"
)

// configureRenderer keeps MyGo's OpenGL probe from loading Mesa's software
// rasterizer when no hardware rendering device is accessible. Mesa's LLVM
// stack is about 50 MB resident; MyGo itself falls back to its CPU renderer
// after the probe, but the driver remains mapped. Setting MYGO_GPU=0 before
// the first window avoids that allocation entirely.
//
// MYGO_GPU set by the user always wins, and a real GPU device keeps the
// accelerated path. See the MyGo rendering guide:
// https://mygo.run/docs/ui/rendering
func configureRenderer() {
	if configureRendererAt("/") {
		log.Print("Pedeef: no accessible GPU; using the CPU renderer (set MYGO_GPU=1 to force OpenGL)")
	}
}

// configureRendererAt reports whether it chose the CPU renderer.
func configureRendererAt(root string) bool {
	if os.Getenv("MYGO_GPU") != "" {
		return false
	}
	if hasGPUDevice(root) {
		return false
	}
	if err := os.Setenv("MYGO_GPU", "0"); err != nil {
		return false
	}
	return true
}

// hasGPUDevice reports whether the system exposes a hardware rendering
// interface. Device nodes are checked rather than sysfs classes: a render
// node that cannot be opened cannot back an OpenGL context either.
func hasGPUDevice(root string) bool {
	for _, pattern := range []string{
		filepath.Join(root, "dev", "nvidia*"),
		filepath.Join(root, "dev", "dri", "renderD*"),
	} {
		matches, _ := filepath.Glob(pattern)
		if len(matches) > 0 {
			return true
		}
	}
	// WSL's DirectX device, usable by Mesa's d3d12 Gallium driver.
	if _, err := os.Stat(filepath.Join(root, "dev", "dxg")); err == nil {
		return true
	}
	return false
}
