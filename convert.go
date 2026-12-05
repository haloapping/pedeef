package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// fileKind is the family of an input file. PDFs merge directly; every other
// kind is converted to a temporary PDF with LibreOffice first.
type fileKind uint8

const (
	kindPDF fileKind = iota
	kindWord
	kindExcel
	kindSlides
	kindImage
	kindText
)

var (
	errNoOfficeConverter = errors.New("LibreOffice is required for document and image files")
	errUnsupportedFile   = errors.New("unsupported file type")
)

// mergeFileExtensions is the file picker's merge filter. It mirrors
// kindForPath; both are kept together so the picker and validation agree.
var mergeFileExtensions = []string{
	"pdf",
	"doc", "docx", "odt", "rtf",
	"xls", "xlsx", "ods",
	"ppt", "pptx", "odp",
	"png", "jpg", "jpeg", "gif", "bmp", "tif", "tiff", "webp", "svg",
	"txt",
}

func kindForPath(path string) (fileKind, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".pdf":
		return kindPDF, true
	case ".doc", ".docx", ".odt", ".rtf":
		return kindWord, true
	case ".xls", ".xlsx", ".ods":
		return kindExcel, true
	case ".ppt", ".pptx", ".odp":
		return kindSlides, true
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".tif", ".tiff", ".webp", ".svg":
		return kindImage, true
	case ".txt":
		return kindText, true
	default:
		return 0, false
	}
}

func (k fileKind) label() string {
	switch k {
	case kindPDF:
		return "PDF"
	case kindWord:
		return "Word document"
	case kindExcel:
		return "Excel workbook"
	case kindSlides:
		return "Presentation"
	case kindImage:
		return "Image"
	case kindText:
		return "Text file"
	default:
		return "File"
	}
}

func (k fileKind) needsConversion() bool { return k != kindPDF }

// previewEntry is one input file as it appears in the merged output.
type previewEntry struct {
	File      sourceFile
	Pages     int
	StartPage int
}

func (e previewEntry) pageRange() string {
	if e.Pages == 1 {
		return fmt.Sprintf("Page %d", e.StartPage)
	}
	return fmt.Sprintf("Pages %d-%d", e.StartPage, e.StartPage+e.Pages-1)
}

// preparedMerge holds converted PDFs and exact page ranges for the preview
// and the final merge. Call discard when the preview is closed or the merged
// output is written.
type preparedMerge struct {
	entries     []previewEntry
	pdfPaths    []string
	pages       int
	tempDir     string
	previewPath string
}

func (p *preparedMerge) sourceBytes() int64 {
	var total int64
	for _, entry := range p.entries {
		total += entry.File.Size
	}
	return total
}

func (p *preparedMerge) discard() {
	if p.tempDir != "" {
		_ = os.RemoveAll(p.tempDir)
		p.tempDir = ""
	}
	if p.previewPath != "" {
		_ = os.Remove(p.previewPath)
		p.previewPath = ""
	}
}

// move changes the output order of prepared files without converting them
// again, and recomputes the page ranges shown in the preview.
func (p *preparedMerge) move(from, to int) {
	if from < 0 || from >= len(p.entries) || to < 0 || to > len(p.entries) {
		return
	}
	entry := p.entries[from]
	path := p.pdfPaths[from]
	p.entries = append(p.entries[:from], p.entries[from+1:]...)
	p.pdfPaths = append(p.pdfPaths[:from], p.pdfPaths[from+1:]...)
	if to > from {
		to--
	}
	if to < 0 {
		to = 0
	}
	if to > len(p.entries) {
		to = len(p.entries)
	}
	p.entries = append(p.entries, previewEntry{})
	copy(p.entries[to+1:], p.entries[to:])
	p.entries[to] = entry
	p.pdfPaths = append(p.pdfPaths, "")
	copy(p.pdfPaths[to+1:], p.pdfPaths[to:])
	p.pdfPaths[to] = path
	p.recomputePageRanges()
}

func (p *preparedMerge) recomputePageRanges() {
	page := 1
	for i := range p.entries {
		p.entries[i].StartPage = page
		page += p.entries[i].Pages
	}
	p.pages = page - 1
}

func (p *preparedMerge) merge(output string, progress Progress) (MergeResult, error) {
	report(progress, "Merging pages", 0, 0)
	return Merge(p.pdfPaths, output, progress)
}

// prepareMerge converts the non-PDF inputs in file order, then reads every
// resulting PDF to produce exact output page ranges. The converted PDFs live
// until discard, so the preview can be saved or opened without repeating the
// slow conversion.
func prepareMerge(files []sourceFile, progress Progress) (*preparedMerge, error) {
	pm := &preparedMerge{}
	convertCount := 0
	for _, file := range files {
		if file.Kind.needsConversion() {
			convertCount++
		}
	}
	if convertCount > 0 {
		tempDir, err := os.MkdirTemp("", "pedeef-merge-*")
		if err != nil {
			return nil, fmt.Errorf("create temporary folder: %w", err)
		}
		pm.tempDir = tempDir
	}
	success := false
	defer func() {
		if !success {
			pm.discard()
		}
	}()
	profileDir := filepath.Join(pm.tempDir, "libreoffice-profile")
	converted := 0
	for _, file := range files {
		pdfPath := file.Path
		if file.Kind.needsConversion() {
			converted++
			report(progress, fmt.Sprintf("Converting %s (%d/%d)", file.Name, converted, convertCount), converted-1, convertCount)
			outDir := filepath.Join(pm.tempDir, fmt.Sprintf("pdf-%d", converted))
			var err error
			pdfPath, err = convertToPDF(file.Path, outDir, profileDir)
			if err != nil {
				return nil, fmt.Errorf("%s couldn't be converted to PDF: %w", file.Name, err)
			}
		}
		info, err := Inspect(pdfPath)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file.Name, err)
		}
		pm.entries = append(pm.entries, previewEntry{
			File:      file,
			Pages:     info.Pages,
			StartPage: pm.pages + 1,
		})
		pm.pages += info.Pages
		pm.pdfPaths = append(pm.pdfPaths, pdfPath)
	}
	success = true
	return pm, nil
}

// mergeToPDF prepares the files and writes the merged PDF in one step.
func mergeToPDF(files []sourceFile, output string, progress Progress) (MergeResult, error) {
	pm, err := prepareMerge(files, progress)
	if err != nil {
		return MergeResult{}, err
	}
	defer pm.discard()
	return pm.merge(output, progress)
}

// findOfficeConverter locates LibreOffice. PEDEEF_SOFFICE can point at a
// specific binary; otherwise common names and platform install locations are
// tried.
func findOfficeConverter() (string, error) {
	if override := strings.TrimSpace(os.Getenv("PEDEEF_SOFFICE")); override != "" {
		if path, err := exec.LookPath(override); err == nil {
			return path, nil
		}
		if info, err := os.Stat(override); err == nil && !info.IsDir() {
			return override, nil
		}
		return "", fmt.Errorf("PEDEEF_SOFFICE points to %q, which is not a usable LibreOffice binary", override)
	}

	for _, name := range []string{"soffice", "libreoffice"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}

	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = append(candidates, "/Applications/LibreOffice.app/Contents/MacOS/soffice")
	case "windows":
		for _, base := range []string{
			os.Getenv("ProgramW6432"),
			os.Getenv("ProgramFiles"),
			os.Getenv("ProgramFiles(x86)"),
		} {
			if base != "" {
				candidates = append(candidates, filepath.Join(base, "LibreOffice", "program", "soffice.exe"))
			}
		}
	case "linux":
		candidates = append(candidates,
			"/usr/lib/libreoffice/program/soffice",
			"/snap/bin/libreoffice",
		)
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, nil
		}
	}
	return "", errNoOfficeConverter
}

const officeConversionTimeout = 3 * time.Minute

// convertToPDF converts one input file to a PDF in outputDir. Each conversion
// gets its own output directory, so two sources with the same base name do
// not collide.
func convertToPDF(input, outputDir, profileDir string) (string, error) {
	converter, err := findOfficeConverter()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return "", fmt.Errorf("create conversion folder: %w", err)
	}
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		return "", fmt.Errorf("create LibreOffice profile: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), officeConversionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, converter,
		"--headless",
		"--norestore",
		"--invisible",
		"--nodefault",
		"--nofirststartwizard",
		"--nolockcheck",
		"-env:UserInstallation="+officeProfileURL(profileDir),
		"--convert-to", "pdf",
		"--outdir", outputDir,
		input,
	)
	hideWindow(cmd)
	if runtime.GOOS == "linux" {
		cmd.Env = append(os.Environ(), "SAL_USE_VCLPLUGIN=svp")
	}
	output, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("LibreOffice timed out after %s", officeConversionTimeout)
	}
	if err != nil {
		return "", fmt.Errorf("LibreOffice couldn't convert it: %s", commandOutput(output, err))
	}

	pdf, err := findConvertedPDF(outputDir)
	if err != nil {
		return "", err
	}
	return pdf, nil
}

func findConvertedPDF(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".pdf") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err == nil && info.Size() > 0 {
			return path, nil
		}
	}
	return "", fmt.Errorf("LibreOffice finished without producing a PDF")
}

func officeProfileURL(dir string) string {
	path := filepath.ToSlash(dir)
	if runtime.GOOS == "windows" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func commandOutput(output []byte, err error) string {
	text := strings.TrimSpace(string(output))
	if text == "" {
		return err.Error()
	}
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			text = line
			break
		}
	}
	const limit = 300
	if len(text) > limit {
		text = text[:limit] + "…"
	}
	return text
}
