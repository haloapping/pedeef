package main

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Progress reports work on a PDF operation. A total of zero means the
// operation is in a phase whose length is not known yet.
type Progress func(stage string, done, total int)

func report(p Progress, stage string, done, total int) {
	if p != nil {
		p(stage, done, total)
	}
}

// MergeResult describes a merged document.
type MergeResult struct {
	Pages int
	Bytes int64
}

// PageRange is a one-based inclusive range of pages.
type PageRange struct {
	From int
	To   int
}

// Len returns the number of pages in the range.
func (r PageRange) Len() int { return r.To - r.From + 1 }

// SplitResult describes the files Split wrote.
type SplitResult struct {
	Files []string
	Pages int
	Bytes int64
}

// ArchiveResult describes the ZIP archive SplitArchive wrote. Entries are
// the PDF file names inside the archive, in creation order.
type ArchiveResult struct {
	Entries []string
	Pages   int
	Bytes   int64
}

// Merge writes the pages of paths, in order, to output. File resources are
// copied as encoded streams, so page rendering is unchanged and no raster
// conversion is performed.
func Merge(paths []string, output string, progress Progress) (MergeResult, error) {
	if len(paths) == 0 {
		return MergeResult{}, fmt.Errorf("no PDFs to merge")
	}
	if strings.TrimSpace(output) == "" {
		return MergeResult{}, fmt.Errorf("no output file")
	}
	if err := refuseSourceOverwrite(output, paths); err != nil {
		return MergeResult{}, err
	}
	docs := make([]*Document, 0, len(paths))
	for i, path := range paths {
		report(progress, fmt.Sprintf("Reading file %d of %d", i+1, len(paths)), i, len(paths))
		doc, err := Open(path)
		if err != nil {
			return MergeResult{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		docs = append(docs, doc)
	}
	totalPages := 0
	for _, doc := range docs {
		totalPages += len(doc.pages)
	}
	if totalPages > 100_000 {
		return MergeResult{}, fmt.Errorf("%w: too many pages to merge", ErrUnsupported)
	}
	jobs := make([]pageJob, 0, totalPages)
	for _, doc := range docs {
		for i := range doc.pages {
			jobs = append(jobs, pageJob{doc: doc, index: i})
		}
	}
	report(progress, "Writing pages", 0, len(jobs))
	b, err := buildMerged(jobs, func(done, total int) {
		report(progress, "Writing pages", done, total)
	})
	if err != nil {
		return MergeResult{}, err
	}
	report(progress, "Saving PDF", len(jobs), len(jobs))
	n, err := b.writeTo(output)
	if err != nil {
		return MergeResult{}, fmt.Errorf("write %s: %w", filepath.Base(output), err)
	}
	return MergeResult{Pages: len(jobs), Bytes: n}, nil
}

// Split writes the pages named by ranges to separate PDFs in outDir. The
// original file is read once and never modified.
func Split(path, outDir string, ranges []PageRange, progress Progress) (SplitResult, error) {
	if strings.TrimSpace(outDir) == "" {
		return SplitResult{}, fmt.Errorf("no output folder")
	}
	if len(ranges) == 0 {
		return SplitResult{}, fmt.Errorf("no page ranges")
	}
	report(progress, "Reading PDF", 0, 0)
	doc, err := Open(path)
	if err != nil {
		return SplitResult{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	pages := len(doc.pages)
	if err := validateSplitRanges(ranges, pages); err != nil {
		return SplitResult{}, err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return SplitResult{}, fmt.Errorf("create output folder: %w", err)
	}
	info, err := os.Stat(outDir)
	if err != nil {
		return SplitResult{}, fmt.Errorf("output folder: %w", err)
	}
	if !info.IsDir() {
		return SplitResult{}, fmt.Errorf("output path is not a folder")
	}

	base := splitBaseName(path)
	var result SplitResult
	for i, r := range ranges {
		report(progress, fmt.Sprintf("Writing file %d of %d", i+1, len(ranges)), i, len(ranges))
		jobs := make([]pageJob, 0, r.Len())
		for page := r.From; page <= r.To; page++ {
			jobs = append(jobs, pageJob{doc: doc, index: page - 1})
		}
		b, err := buildMerged(jobs, nil)
		if err != nil {
			removeFiles(result.Files)
			return SplitResult{}, err
		}
		path := uniqueOutputPath(outDir, splitStem(base, r, pages))
		n, err := b.writeTo(path)
		if err != nil {
			removeFiles(result.Files)
			return SplitResult{}, fmt.Errorf("write %s: %w", filepath.Base(path), err)
		}
		result.Files = append(result.Files, path)
		result.Pages += r.Len()
		result.Bytes += n
	}
	report(progress, "Done", len(ranges), len(ranges))
	return result, nil
}

// SplitArchive writes the pages named by ranges to a ZIP archive, one PDF
// per range. The archive uses the standard ZIP format, which WinRAR, Finder,
// Explorer, and every other common extractor can open; this package does not
// implement the proprietary RAR format.
func SplitArchive(path, archivePath string, ranges []PageRange, progress Progress) (ArchiveResult, error) {
	if strings.TrimSpace(archivePath) == "" {
		return ArchiveResult{}, fmt.Errorf("no output archive")
	}
	if len(ranges) == 0 {
		return ArchiveResult{}, fmt.Errorf("no page ranges")
	}
	report(progress, "Reading PDF", 0, 0)
	doc, err := Open(path)
	if err != nil {
		return ArchiveResult{}, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	pages := len(doc.pages)
	if err := validateSplitRanges(ranges, pages); err != nil {
		return ArchiveResult{}, err
	}
	same, err := sameCanonicalFile(archivePath, path)
	if err != nil {
		return ArchiveResult{}, err
	}
	if same {
		return ArchiveResult{}, fmt.Errorf("choose a different archive: it is the PDF being split")
	}
	outDir := filepath.Dir(archivePath)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return ArchiveResult{}, fmt.Errorf("create output folder: %w", err)
	}
	tmp, err := os.CreateTemp(outDir, ".pedeef-*.tmp")
	if err != nil {
		return ArchiveResult{}, err
	}
	tmpName := tmp.Name()
	success := false
	defer func() {
		if !success {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()

	buffered := acquireBufferedWriter(tmp)
	defer releaseBufferedWriter(buffered)
	archive := &countingWriter{w: buffered}
	zw := zip.NewWriter(archive)
	base := splitBaseName(path)
	used := map[string]bool{}
	var result ArchiveResult
	for i, r := range ranges {
		report(progress, fmt.Sprintf("Writing file %d of %d", i+1, len(ranges)), i, len(ranges))
		jobs := make([]pageJob, 0, r.Len())
		for page := r.From; page <= r.To; page++ {
			jobs = append(jobs, pageJob{doc: doc, index: page - 1})
		}
		b, err := buildMerged(jobs, nil)
		if err != nil {
			_ = zw.Close()
			return ArchiveResult{}, err
		}
		name := uniqueArchiveName(splitStem(base, r, pages), used)
		header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()}
		header.SetMode(0o644)
		entry, err := zw.CreateHeader(header)
		if err != nil {
			_ = zw.Close()
			return ArchiveResult{}, fmt.Errorf("add %s: %w", name, err)
		}
		if err := b.writePDF(&countingWriter{w: entry}); err != nil {
			_ = zw.Close()
			return ArchiveResult{}, fmt.Errorf("write %s: %w", name, err)
		}
		result.Entries = append(result.Entries, name)
		result.Pages += r.Len()
	}
	if err := zw.Close(); err != nil {
		return ArchiveResult{}, fmt.Errorf("finish ZIP archive: %w", err)
	}
	if err := buffered.Flush(); err != nil {
		return ArchiveResult{}, err
	}
	if err := tmp.Sync(); err != nil {
		return ArchiveResult{}, err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return ArchiveResult{}, err
	}
	if err := tmp.Close(); err != nil {
		return ArchiveResult{}, err
	}
	if err := os.Rename(tmpName, archivePath); err != nil {
		return ArchiveResult{}, err
	}
	success = true
	result.Bytes = archive.n
	report(progress, "Done", len(ranges), len(ranges))
	return result, nil
}

func validateSplitRanges(ranges []PageRange, pages int) error {
	for _, r := range ranges {
		if r.From < 1 || r.To < r.From || r.To > pages {
			return fmt.Errorf("page range %d-%d is outside this %d-page PDF", r.From, r.To, pages)
		}
	}
	return nil
}

func splitBaseName(path string) string {
	base := filepath.Base(path)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	base = safeFileStem(base)
	if base == "" {
		return "document"
	}
	return base
}

func uniqueArchiveName(stem string, used map[string]bool) string {
	name := stem + ".pdf"
	if !used[name] {
		used[name] = true
		return name
	}
	for i := 2; i < 10_000; i++ {
		candidate := fmt.Sprintf("%s (%d).pdf", stem, i)
		if !used[candidate] {
			used[candidate] = true
			return candidate
		}
	}
	name = fmt.Sprintf("%s (new).pdf", stem)
	used[name] = true
	return name
}

func sameCanonicalFile(a, b string) (bool, error) {
	aAbs, err := filepath.Abs(a)
	if err != nil {
		return false, err
	}
	bAbs, err := filepath.Abs(b)
	if err != nil {
		return false, err
	}
	if samePath(filepath.Clean(aAbs), filepath.Clean(bAbs)) {
		return true, nil
	}
	aInfo, err := os.Stat(a)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	bInfo, err := os.Stat(b)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return os.SameFile(aInfo, bInfo), nil
}

// PageRanges splits every page into its own PDF.
func PageRanges(pages int) []PageRange {
	out := make([]PageRange, pages)
	for i := range out {
		out[i] = PageRange{From: i + 1, To: i + 1}
	}
	return out
}

func removeFiles(paths []string) {
	for _, path := range paths {
		_ = os.Remove(path)
	}
}

func splitStem(base string, r PageRange, pages int) string {
	if r.From == r.To {
		width := len(strconv.Itoa(pages))
		if width < 3 {
			width = 3
		}
		return fmt.Sprintf("%s - page %0*d", base, width, r.From)
	}
	return fmt.Sprintf("%s - pages %d-%d", base, r.From, r.To)
}

func uniqueOutputPath(dir, stem string) string {
	path := filepath.Join(dir, stem+".pdf")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return path
	}
	for i := 2; i < 10_000; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s (%d).pdf", stem, i))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s (new).pdf", stem))
}

func safeFileStem(stem string) string {
	var b strings.Builder
	for _, r := range stem {
		switch {
		case r == 0 || r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			b.WriteRune('-')
		case r < 0x20:
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	out = strings.TrimRight(out, ". ")
	// Leave room for the generated suffix and .pdf while staying well below
	// common filesystem limits. Truncate on a rune boundary.
	for len(out) > 180 {
		_, size := utf8.DecodeLastRuneInString(out)
		if size <= 0 {
			break
		}
		out = strings.TrimRight(out[:len(out)-size], ". ")
	}
	return out
}

// refuseSourceOverwrite prevents a merge from replacing one of its inputs,
// which would destroy a source the user may still need.
func refuseSourceOverwrite(output string, inputs []string) error {
	outAbs, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	outAbs = filepath.Clean(outAbs)
	for _, input := range inputs {
		inAbs, err := filepath.Abs(input)
		if err != nil {
			return err
		}
		if samePath(outAbs, filepath.Clean(inAbs)) {
			return fmt.Errorf("choose a different output file: %s is one of the PDFs being merged", filepath.Base(input))
		}
	}
	outInfo, err := os.Stat(outAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, input := range inputs {
		inInfo, err := os.Stat(input)
		if err != nil {
			continue
		}
		if os.SameFile(outInfo, inInfo) {
			return fmt.Errorf("choose a different output file: %s is one of the PDFs being merged", filepath.Base(input))
		}
	}
	return nil
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
