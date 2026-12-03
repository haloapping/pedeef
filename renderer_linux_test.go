//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHasGPUDevice(t *testing.T) {
	empty := t.TempDir()
	if hasGPUDevice(empty) {
		t.Fatal("empty root reported a GPU")
	}

	renderRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(renderRoot, "dev", "dri"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(renderRoot, "dev", "dri", "renderD128"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !hasGPUDevice(renderRoot) {
		t.Fatal("render node was not detected")
	}

	nvidiaRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(nvidiaRoot, "dev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nvidiaRoot, "dev", "nvidiactl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !hasGPUDevice(nvidiaRoot) {
		t.Fatal("NVIDIA device was not detected")
	}

	wslRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(wslRoot, "dev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wslRoot, "dev", "dxg"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !hasGPUDevice(wslRoot) {
		t.Fatal("WSL DirectX device was not detected")
	}
}

func TestConfigureRendererAt(t *testing.T) {
	t.Setenv("MYGO_GPU", "")
	if !configureRendererAt(t.TempDir()) {
		t.Fatal("renderer was not switched to CPU without a GPU")
	}
	if got := os.Getenv("MYGO_GPU"); got != "0" {
		t.Fatalf("MYGO_GPU = %q, want 0", got)
	}
}

func TestConfigureRendererRespectsEnvironment(t *testing.T) {
	t.Setenv("MYGO_GPU", "1")
	if configureRendererAt(t.TempDir()) {
		t.Fatal("renderer overrode MYGO_GPU=1")
	}
}
