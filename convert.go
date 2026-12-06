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
	errNoOfficeConverter = errors.New("LibreOffice is required for this document or image file")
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
	nativeCount := 0
	for _, file := range files {
		if file.Kind.needsConversion() {
			convertCount++
			if file.Kind == kindImage && canConvertImageNatively(file.Path) {
				nativeCount++
			}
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
	pdfPaths := make([]string, len(files))
	officeJobList := make([]officeTask, 0, convertCount)
	nativeDone := 0
	for i, file := range files {
		if !file.Kind.needsConversion() {
			pdfPaths[i] = file.Path
			continue
		}
		if file.Kind == kindImage && canConvertImageNatively(file.Path) {
			nativeDone++
			report(progress, fmt.Sprintf("Embedding image %s (%d/%d)", file.Name, nativeDone, nativeCount), nativeDone-1, nativeCount)
			out := filepath.Join(pm.tempDir, fmt.Sprintf("image-%d.pdf", i))
			if _, err := imageToPDF(file.Path, out); err != nil {
				return nil, fmt.Errorf("%s couldn't be converted to PDF: %w", file.Name, err)
			}
			pdfPaths[i] = out
			continue
		}
		stem := strings.TrimSuffix(filepath.Base(file.Path), filepath.Ext(file.Path))
		if stem == "" {
			stem = "document"
		}
		officeJobList = append(officeJobList, officeTask{index: i, file: file, stem: stem})
	}
	if len(officeJobList) > 0 {
		profileDir := filepath.Join(pm.tempDir, "libreoffice-profile")
		converted, err := convertOfficeFiles(officeJobList, pm.tempDir, profileDir, progress)
		if err != nil {
			return nil, err
		}
		for index, path := range converted {
			pdfPaths[index] = path
		}
	}
	report(progress, "Reading pages", 0, len(files))
	for i, file := range files {
		if pdfPaths[i] == "" {
			return nil, fmt.Errorf("%s wasn't converted", file.Name)
		}
		info, err := Inspect(pdfPaths[i])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file.Name, err)
		}
		pm.entries = append(pm.entries, previewEntry{
			File:      file,
			Pages:     info.Pages,
			StartPage: pm.pages + 1,
		})
		pm.pages += info.Pages
		pm.pdfPaths = append(pm.pdfPaths, pdfPaths[i])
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

var errOfficeConversionTimeout = errors.New("LibreOffice conversion timed out")

type officeTask struct {
	index int
	file  sourceFile
	stem  string
}

type officeBatch struct {
	outDir string
	jobs   []officeTask
	stems  map[string]struct{}
	inputs []string
}

// planOfficeBatches packs conversions into LibreOffice runs whose output names
// cannot collide. Documents with the same base name go into different runs.
func planOfficeBatches(tasks []officeTask, tempDir string) []officeBatch {
	var batches []officeBatch
	for _, task := range tasks {
		key := strings.ToLower(task.stem)
		placed := false
		for i := range batches {
			if _, exists := batches[i].stems[key]; exists {
				continue
			}
			batches[i].jobs = append(batches[i].jobs, task)
			batches[i].stems[key] = struct{}{}
			batches[i].inputs = append(batches[i].inputs, task.file.Path)
			placed = true
			break
		}
		if placed {
			continue
		}
		batch := officeBatch{
			outDir: filepath.Join(tempDir, fmt.Sprintf("libreoffice-%d", len(batches))),
			jobs:   []officeTask{task},
			stems:  map[string]struct{}{key: {}},
			inputs: []string{task.file.Path},
		}
		batches = append(batches, batch)
	}
	return batches
}

// convertOfficeFiles converts all LibreOffice-backed inputs in as few
// processes as possible. A missing output is retried alone so a bad file does
// not hide the reason or discard the files that did convert.
func convertOfficeFiles(tasks []officeTask, tempDir, profileDir string, progress Progress) (map[int]string, error) {
	converted := make(map[int]string, len(tasks))
	if len(tasks) == 0 {
		return converted, nil
	}
	converter, err := findOfficeConverter()
	if err != nil {
		return nil, err
	}
	batches := planOfficeBatches(tasks, tempDir)
	for bi := range batches {
		batch := &batches[bi]
		report(progress, fmt.Sprintf("Converting %s with LibreOffice", plural(len(batch.jobs), "file", "files")), bi, len(batches))
		timeout := officeConversionTimeout * time.Duration(len(batch.jobs))
		if timeout > 20*time.Minute {
			timeout = 20 * time.Minute
		}
		output, batchErr := runLibreOffice(converter, batch.inputs, batch.outDir, profileDir, timeout)
		if errors.Is(batchErr, errOfficeConversionTimeout) {
			return nil, batchErr
		}
		for ji, task := range batch.jobs {
			if pdf, ok := findPDFForStem(batch.outDir, task.stem); ok {
				converted[task.index] = pdf
				continue
			}
			report(progress, "Converting "+task.file.Name, 0, 0)
			retryDir := filepath.Join(tempDir, fmt.Sprintf("retry-%d-%d", bi, ji))
			pdf, singleErr := convertToPDF(task.file.Path, retryDir, profileDir)
			if singleErr != nil {
				if batchErr != nil {
					return nil, fmt.Errorf("%s couldn't be converted to PDF: %v (LibreOffice: %s)",
						task.file.Name, singleErr, commandOutput(output, batchErr))
				}
				return nil, fmt.Errorf("%s couldn't be converted to PDF: %w", task.file.Name, singleErr)
			}
			converted[task.index] = pdf
		}
	}
	return converted, nil
}

func libreOfficeArgs(profileDir, outputDir string, inputs []string) []string {
	args := []string{
		"--headless",
		"--norestore",
		"--invisible",
		"--nodefault",
		"--nofirststartwizard",
		"--nolockcheck",
		"-env:UserInstallation=" + officeProfileURL(profileDir),
		"--convert-to", "pdf",
		"--outdir", outputDir,
	}
	return append(args, inputs...)
}

func runLibreOffice(converter string, inputs []string, outputDir, profileDir string, timeout time.Duration) ([]byte, error) {
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return nil, fmt.Errorf("create conversion folder: %w", err)
	}
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		return nil, fmt.Errorf("create LibreOffice profile: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, converter, libreOfficeArgs(profileDir, outputDir, inputs)...)
	hideWindow(cmd)
	if runtime.GOOS == "linux" {
		cmd.Env = append(os.Environ(), "SAL_USE_VCLPLUGIN=svp")
	}
	output, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return output, fmt.Errorf("%w after %s", errOfficeConversionTimeout, timeout)
	}
	return output, err
}

func findPDFForStem(dir, stem string) (string, bool) {
	candidate := filepath.Join(dir, stem+".pdf")
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Size() > 0 {
		return candidate, true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".pdf") {
			continue
		}
		nameStem := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		if !strings.EqualFold(nameStem, stem) {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.Size() > 0 {
			return filepath.Join(dir, entry.Name()), true
		}
	}
	return "", false
}

// convertToPDF converts one input file to a PDF in outputDir. Each conversion
// gets its own output directory, so two sources with the same base name do
// not collide.
func convertToPDF(input, outputDir, profileDir string) (string, error) {
	converter, err := findOfficeConverter()
	if err != nil {
		return "", err
	}
	output, err := runLibreOffice(converter, []string{input}, outputDir, profileDir, officeConversionTimeout)
	if errors.Is(err, errOfficeConversionTimeout) {
		return "", err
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
