package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var errNoPDFRenderer = errors.New("a PDF page renderer is required to edit PDFs")

const (
	editRenderDPI     = 110
	editRenderTimeout = 90 * time.Second
)

// renderPDFPage renders one visible page to PNG bytes for the editor preview.
// Poppler's pdftoppm is used when present; otherwise LibreOffice renders a
// temporary one-page PDF.
func renderPDFPage(path string, page int) ([]byte, error) {
	if renderer, err := exec.LookPath("pdftoppm"); err == nil {
		return renderPDFPagePoppler(renderer, path, page)
	}
	if _, err := findOfficeConverter(); err == nil {
		return renderPDFPageOffice(path, page)
	}
	return nil, errNoPDFRenderer
}

func renderPDFPagePoppler(renderer, path string, page int) ([]byte, error) {
	dir, err := os.MkdirTemp("", "pedeef-render-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	prefix := filepath.Join(dir, "page")
	ctx, cancel := context.WithTimeout(context.Background(), editRenderTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, renderer,
		"-png",
		"-r", strconv.Itoa(editRenderDPI),
		"-f", strconv.Itoa(page+1),
		"-l", strconv.Itoa(page+1),
		"-singlefile",
		"-cropbox",
		path, prefix,
	)
	hideWindow(cmd)
	output, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("PDF page rendering timed out")
	}
	if err != nil {
		return nil, fmt.Errorf("Poppler couldn't render the page: %s", commandOutput(output, err))
	}
	data, err := os.ReadFile(prefix + ".png")
	if err != nil {
		return nil, fmt.Errorf("Poppler produced no page image: %w", err)
	}
	return data, nil
}

func renderPDFPageOffice(path string, page int) ([]byte, error) {
	converter, err := findOfficeConverter()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "pedeef-render-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	pagePDF := filepath.Join(dir, "page.pdf")
	doc, err := Open(path)
	if err != nil {
		return nil, err
	}
	if page < 0 || page >= len(doc.pages) {
		return nil, fmt.Errorf("page %d is out of range", page+1)
	}
	b, err := buildMerged([]pageJob{{doc: doc, index: page}}, nil)
	if err != nil {
		return nil, err
	}
	if _, err := b.writeTo(pagePDF); err != nil {
		return nil, err
	}
	outDir := filepath.Join(dir, "images")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	profile := filepath.Join(dir, "libreoffice-profile")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), editRenderTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, converter,
		"--headless",
		"--norestore",
		"--invisible",
		"--nodefault",
		"--nofirststartwizard",
		"--nolockcheck",
		"-env:UserInstallation="+officeProfileURL(profile),
		"--convert-to", "png",
		"--outdir", outDir,
		pagePDF,
	)
	hideWindow(cmd)
	if runtime.GOOS == "linux" {
		cmd.Env = append(os.Environ(), "SAL_USE_VCLPLUGIN=svp")
	}
	output, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("LibreOffice page rendering timed out")
	}
	if err != nil {
		return nil, fmt.Errorf("LibreOffice couldn't render the page: %s", commandOutput(output, err))
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".png") {
			continue
		}
		return os.ReadFile(filepath.Join(outDir, entry.Name()))
	}
	return nil, fmt.Errorf("LibreOffice produced no page image")
}
