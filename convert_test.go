package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKindForPath(t *testing.T) {
	tests := map[string]fileKind{
		"report.pdf": kindPDF,
		"brief.DOCX": kindWord,
		"sheet.xlsx": kindExcel,
		"deck.pptx":  kindSlides,
		"photo.JPEG": kindImage,
		"scan.tiff":  kindImage,
		"notes.txt":  kindText,
	}
	for name, want := range tests {
		got, ok := kindForPath(name)
		if !ok || got != want {
			t.Errorf("kindForPath(%q) = %v, %v; want %v", name, got, ok, want)
		}
	}
	if _, ok := kindForPath("archive.zip"); ok {
		t.Error("kindForPath accepted an unsupported extension")
	}
}

func TestOfficeConverterOverride(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "soffice")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PEDEEF_SOFFICE", fake)
	got, err := findOfficeConverter()
	if err != nil {
		t.Fatal(err)
	}
	if got != fake {
		t.Errorf("findOfficeConverter() = %q, want %q", got, fake)
	}
}

// TestConvertTextToPDF needs a real LibreOffice install, so it is skipped on
// machines without one. It covers the same converter path used for Word,
// Excel, presentation, and image inputs.
func TestConvertTextToPDF(t *testing.T) {
	if _, err := findOfficeConverter(); err != nil {
		t.Skip("LibreOffice is not installed:", err)
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(input, []byte("Pedeef conversion test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "out")
	profile := filepath.Join(dir, "profile")
	pdfPath, err := convertToPDF(input, outDir, profile)
	if err != nil {
		t.Fatal(err)
	}
	info, err := Inspect(pdfPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Pages != 1 {
		t.Errorf("converted text has %d pages, want 1", info.Pages)
	}
}

func TestMergeMixedFiles(t *testing.T) {
	if _, err := findOfficeConverter(); err != nil {
		t.Skip("LibreOffice is not installed:", err)
	}
	dir := t.TempDir()
	pdfInput := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(pdfInput, makeClassicPDF("PDF page"), 0o600); err != nil {
		t.Fatal(err)
	}
	textInput := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(textInput, []byte("Converted text page\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "merged.pdf")
	res, err := mergeToPDF([]sourceFile{
		{Path: textInput, Name: "notes.txt", Kind: kindText, Size: 20},
		{Path: pdfInput, Name: "report.pdf", Kind: kindPDF, Pages: 1, Size: 100},
	}, output, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Pages != 2 {
		t.Errorf("merged %d pages, want 2", res.Pages)
	}
	info, err := Inspect(output)
	if err != nil {
		t.Fatal(err)
	}
	if info.Pages != 2 {
		t.Errorf("output has %d pages, want 2", info.Pages)
	}
}

func TestMergeFilterExtensionsHaveKinds(t *testing.T) {
	for _, ext := range mergeFileExtensions {
		if _, ok := kindForPath("file." + ext); !ok {
			t.Errorf("picker extension %q has no file kind", ext)
		}
	}
}

func TestPrepareMergePageRanges(t *testing.T) {
	first := writeTemp(t, "first.pdf", makeClassicPDF("One", "Two"))
	second := writeTemp(t, "second.pdf", makeClassicPDF("Three"))
	pm, err := prepareMerge([]sourceFile{
		{Path: first, Name: "first.pdf", Kind: kindPDF, Pages: 2, Size: 10},
		{Path: second, Name: "second.pdf", Kind: kindPDF, Pages: 1, Size: 10},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pm.discard()
	if pm.pages != 3 || len(pm.entries) != 2 {
		t.Fatalf("prepared %d pages from %d entries, want 3 from 2", pm.pages, len(pm.entries))
	}
	if got, want := pm.entries[0].pageRange(), "Pages 1-2"; got != want {
		t.Errorf("first range = %q, want %q", got, want)
	}
	if got, want := pm.entries[1].pageRange(), "Page 3"; got != want {
		t.Errorf("second range = %q, want %q", got, want)
	}
	if pm.tempDir != "" {
		t.Errorf("PDF-only preview created a temp directory: %s", pm.tempDir)
	}
	output := filepath.Join(t.TempDir(), "preview.pdf")
	res, err := pm.merge(output, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Pages != 3 {
		t.Errorf("preview merge wrote %d pages, want 3", res.Pages)
	}
	info, err := Inspect(output)
	if err != nil {
		t.Fatal(err)
	}
	if info.Pages != 3 {
		t.Errorf("preview output has %d pages, want 3", info.Pages)
	}
}
