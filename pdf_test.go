package main

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// --- Fixtures -----------------------------------------------------------

// makeClassicPDF builds a small, valid PDF with a classic cross-reference
// table. Page boxes and resources are inherited from the /Pages node, which
// exercises the inheritance path.
func makeClassicPDF(texts ...string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offsets := map[int]int{}
	writeObj := func(num int, body []byte) {
		offsets[num] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n", num)
		buf.Write(body)
		buf.WriteString("\nendobj\n")
	}
	pageStart := 4
	contentStart := pageStart + len(texts)
	catalog := []byte("<< /Type /Catalog /Pages 2 0 R >>")
	pages := []byte(fmt.Sprintf(
		"<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 420 300] /Resources << /Font << /F1 3 0 R >> >> >>",
		kidsRefs(pageStart, len(texts)), len(texts)))
	font := []byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	writeObj(1, catalog)
	writeObj(2, pages)
	writeObj(3, font)
	for i := range texts {
		page := []byte(fmt.Sprintf(
			"<< /Type /Page /Parent 2 0 R /Contents %d 0 R >>", contentStart+i))
		writeObj(pageStart+i, page)
	}
	for i, text := range texts {
		content := []byte(fmt.Sprintf("BT /F1 24 Tf 72 150 Td (%s) Tj ET", escapeLiteral(text)))
		body := []byte(fmt.Sprintf("<< /Length %d >>\nstream\n", len(content)))
		body = append(body, content...)
		body = append(body, '\n')
		body = append(body, []byte("endstream")...)
		writeObj(contentStart+i, body)
	}
	xrefAt := buf.Len()
	size := contentStart + len(texts)
	fmt.Fprintf(&buf, "xref\n0 %d\n", size)
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i < size; i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", size, xrefAt)
	return buf.Bytes()
}

func kidsRefs(first, n int) string {
	var parts []string
	for i := 0; i < n; i++ {
		parts = append(parts, fmt.Sprintf("%d 0 R", first+i))
	}
	return strings.Join(parts, " ")
}

func escapeLiteral(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `(`, `\(`)
	s = strings.ReplaceAll(s, `)`, `\)`)
	return s
}

// makeObjectStreamPDF builds a PDF 1.5 file whose catalog, page tree, page
// and font live in a compressed object stream, and whose cross-reference
// table is a compressed xref stream. It is the shape used by many modern
// office and browser exports.
func makeObjectStreamPDF(text string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.5\n%\xe2\xe3\xcf\xd3\n")
	offsets := map[int]int{}
	writeObj := func(num int, body []byte) {
		offsets[num] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n", num)
		buf.Write(body)
		buf.WriteString("\nendobj\n")
	}
	content := []byte("BT /F1 22 Tf 60 120 Td (" + escapeLiteral(text) + ") Tj ET")
	contentBody := []byte(fmt.Sprintf("<< /Length %d >>\nstream\n", len(content)))
	contentBody = append(contentBody, content...)
	contentBody = append(contentBody, []byte("\nendstream")...)
	writeObj(5, contentBody)

	obj1 := []byte("<< /Type /Catalog /Pages 2 0 R >>")
	obj2 := []byte("<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 500 400] >>")
	obj3 := []byte("<< /Type /Page /Parent 2 0 R /Contents 5 0 R /Resources << /Font << /F1 4 0 R >> >> >>")
	obj4 := []byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	objs := [][]byte{obj1, obj2, obj3, obj4}
	var header, values bytes.Buffer
	for i, obj := range objs {
		fmt.Fprintf(&header, "%d %d ", i+1, values.Len())
		values.Write(obj)
		values.WriteByte('\n')
	}
	// Header offsets are relative to the first object after /First, so the
	// header needs to know its own final length. Rebuild once, since adding
	// numbers can change the header's size.
	for pass := 0; pass < 4; pass++ {
		first := header.Len()
		header.Reset()
		values.Reset()
		for i, obj := range objs {
			fmt.Fprintf(&header, "%d %d ", i+1, values.Len())
			values.Write(obj)
			values.WriteByte('\n')
		}
		if header.Len() == first {
			break
		}
	}
	raw := append(append([]byte{}, header.Bytes()...), values.Bytes()...)
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	objStmDict := []byte(fmt.Sprintf(
		"<< /Type /ObjStm /N %d /First %d /Filter /FlateDecode /Length %d >>",
		len(objs), header.Len(), compressed.Len()))
	objStmBody := append(append([]byte{}, objStmDict...), "\nstream\n"...)
	objStmBody = append(objStmBody, compressed.Bytes()...)
	objStmBody = append(objStmBody, "\nendstream"...)
	writeObj(6, objStmBody)

	xrefAt := buf.Len()
	// One byte for the type, four for the field, two for the generation or
	// object-stream index.
	rows := make([]byte, 0, 8*7)
	addRow := func(typ byte, f2, f3 int) {
		rows = append(rows, typ)
		rows = append(rows, byte(f2>>24), byte(f2>>16), byte(f2>>8), byte(f2))
		rows = append(rows, byte(f3>>8), byte(f3))
	}
	addRow(0, 0, 65535)
	addRow(2, 6, 0) // object 1, index 0
	addRow(2, 6, 1) // object 2, index 1
	addRow(2, 6, 2) // object 3, index 2
	addRow(2, 6, 3) // object 4, index 3
	addRow(1, offsets[5], 0)
	addRow(1, offsets[6], 0)
	addRow(1, xrefAt, 0)
	var xrefCompressed bytes.Buffer
	zw = zlib.NewWriter(&xrefCompressed)
	_, _ = zw.Write(rows)
	_ = zw.Close()
	xrefDict := []byte(fmt.Sprintf(
		"<< /Type /XRef /Size 8 /W [1 4 2] /Root 1 0 R /Filter /FlateDecode /Length %d >>",
		xrefCompressed.Len()))
	writeObj(7, append(append(append([]byte{}, xrefDict...), "\nstream\n"...), append(xrefCompressed.Bytes(), []byte("\nendstream")...)...))
	_ = xrefAt
	fmt.Fprintf(&buf, "startxref\n%d\n%%%%EOF\n", xrefAt)
	return buf.Bytes()
}

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// --- Parsing ------------------------------------------------------------

func TestParseClassicWithInheritedPageAttributes(t *testing.T) {
	d, err := parseDocument(makeClassicPDF("One", "Two"), "fixture.pdf")
	if err != nil {
		t.Fatal(err)
	}
	pages := d.Pages()
	if len(pages) != 2 {
		t.Fatalf("got %d pages, want 2", len(pages))
	}
	for i, page := range pages {
		if page.Dict["MediaBox"] == nil {
			t.Errorf("page %d lost its inherited MediaBox", i+1)
		}
		if page.Dict["Resources"] == nil {
			t.Errorf("page %d lost its inherited Resources", i+1)
		}
		if got := page.Dict["Parent"]; got == nil {
			t.Errorf("page %d has no parent", i+1)
		}
	}
}

func TestParseClassicPages(t *testing.T) {
	d, err := parseDocument(makeClassicPDF("Alpha", "Beta", "Gamma"), "fixture.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Pages()) != 3 {
		t.Fatalf("got %d pages, want 3", len(d.Pages()))
	}
}

func TestParseObjectAndXrefStreams(t *testing.T) {
	d, err := parseDocument(makeObjectStreamPDF("Compressed hello"), "objstm.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Pages()) != 1 {
		t.Fatalf("got %d pages, want 1", len(d.Pages()))
	}
	page := d.Pages()[0].Dict
	if page["Resources"] == nil {
		t.Fatal("page resources missing")
	}
	contents, ok := page["Contents"].(Ref)
	if !ok {
		t.Fatalf("contents is %T, want a reference", page["Contents"])
	}
	stream, err := d.Resolve(contents)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := stream.(Stream)
	if !ok {
		t.Fatalf("content is %T, want a stream", stream)
	}
	if !bytes.Contains(s.Data, []byte("Compressed hello")) {
		t.Fatalf("content stream %q does not preserve the page text", s.Data)
	}
	mediaBox, err := d.Resolve(d.Pages()[0].Dict["MediaBox"])
	if err != nil {
		t.Fatal(err)
	}
	if got := len(mediaBox.(Array)); got != 4 {
		t.Fatalf("MediaBox has %d values", got)
	}
}

func TestRejectEncrypted(t *testing.T) {
	data := makeClassicPDF("Secret")
	i := bytes.Index(data, []byte("trailer\n<<"))
	if i < 0 {
		t.Fatal("fixture trailer not found")
	}
	data = append(data[:i], append([]byte("trailer\n<< /Encrypt 3 0 R"), data[i+len("trailer\n<<"):]...)...)
	if _, err := parseDocument(data, "secret.pdf"); !errors.Is(err, ErrEncrypted) {
		t.Fatalf("got %v, want ErrEncrypted", err)
	}
}

func TestRejectCorrupt(t *testing.T) {
	if _, err := parseDocument([]byte("this is not a PDF"), "bad.pdf"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("got %v, want ErrCorrupt", err)
	}
	valid := makeClassicPDF("One")
	if _, err := parseDocument(valid[:len(valid)/2], "truncated.pdf"); err == nil {
		t.Fatal("truncated PDF parsed without an error")
	}
}

// --- Merging ------------------------------------------------------------

func TestMergePreservesOrderAndPageGeometry(t *testing.T) {
	a := writeTemp(t, "first.pdf", makeClassicPDF("Alpha", "Beta"))
	b := writeTemp(t, "second.pdf", makeClassicPDF("Gamma"))
	out := filepath.Join(t.TempDir(), "merged.pdf")
	var stages []string
	res, err := Merge([]string{a, b}, out, func(stage string, done, total int) {
		stages = append(stages, stage)
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Pages != 3 {
		t.Fatalf("merged %d pages, want 3", res.Pages)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) == 0 {
		t.Error("no progress was reported")
	}
	textPositions := []int{
		bytes.Index(data, []byte("Alpha")),
		bytes.Index(data, []byte("Beta")),
		bytes.Index(data, []byte("Gamma")),
	}
	for i, pos := range textPositions {
		if pos < 0 {
			t.Fatalf("merged file lost page %d text", i+1)
		}
		if i > 0 && pos < textPositions[i-1] {
			t.Errorf("page %d appears before page %d", i+1, i)
		}
	}
	d, err := parseDocument(data, "merged.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Pages()) != 3 {
		t.Fatalf("merged file parses as %d pages, want 3", len(d.Pages()))
	}
	for _, page := range d.Pages() {
		box, _, err := visiblePageBox(d, page, "MediaBox")
		if err != nil {
			t.Fatal(err)
		}
		if box != [4]float64{0, 0, 420, 300} {
			t.Errorf("page box is %v, want inherited 420x300", box)
		}
	}
}

func TestMergeRefusesToOverwriteSource(t *testing.T) {
	src := writeTemp(t, "source.pdf", makeClassicPDF("One"))
	_, err := Merge([]string{src}, src, nil)
	if err == nil || !strings.Contains(err.Error(), "different output") {
		t.Fatalf("got %v, want source overwrite refusal", err)
	}
}

func TestMergeObjectStreamPDF(t *testing.T) {
	a := writeTemp(t, "objstm.pdf", makeObjectStreamPDF("Object stream page"))
	out := filepath.Join(t.TempDir(), "merged.pdf")
	if _, err := Merge([]string{a}, out, nil); err != nil {
		t.Fatal(err)
	}
	d, err := Open(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Pages()) != 1 {
		t.Fatalf("got %d pages, want 1", len(d.Pages()))
	}
}

// --- Splitting ----------------------------------------------------------

func TestSplitEveryPage(t *testing.T) {
	src := writeTemp(t, "report.pdf", makeClassicPDF("First", "Second", "Third"))
	dir := t.TempDir()
	res, err := Split(src, dir, PageRanges(3), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 3 || res.Pages != 3 {
		t.Fatalf("got %d files / %d pages, want 3 / 3", len(res.Files), res.Pages)
	}
	wants := []string{"First", "Second", "Third"}
	for i, path := range res.Files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(data, []byte(wants[i])) {
			t.Errorf("%s does not contain %q", filepath.Base(path), wants[i])
		}
		if !strings.Contains(filepath.Base(path), fmt.Sprintf("page %03d", i+1)) {
			t.Errorf("unexpected split name %q", filepath.Base(path))
		}
		d, err := parseDocument(data, path)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Pages()) != 1 {
			t.Errorf("%s has %d pages, want 1", path, len(d.Pages()))
		}
	}
}

func TestSplitRangesAndUniqueNames(t *testing.T) {
	src := writeTemp(t, "report.pdf", makeClassicPDF("First", "Second", "Third", "Fourth"))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "report - pages 1-2.pdf"), []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Split(src, dir, []PageRange{{1, 2}, {4, 4}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 2 {
		t.Fatalf("got %d files, want 2", len(res.Files))
	}
	if got := filepath.Base(res.Files[0]); got != "report - pages 1-2 (2).pdf" {
		t.Errorf("first file is %q, want a unique name", got)
	}
	if got := filepath.Base(res.Files[1]); got != "report - page 004.pdf" {
		t.Errorf("second file is %q", got)
	}
	old, err := os.ReadFile(filepath.Join(dir, "report - pages 1-2.pdf"))
	if err != nil || string(old) != "existing" {
		t.Fatalf("Split overwrote an existing file: %q, %v", old, err)
	}
}

func TestSplitArchive(t *testing.T) {
	src := writeTemp(t, "report.pdf", makeClassicPDF("First", "Second", "Third", "Fourth"))
	archive := filepath.Join(t.TempDir(), "report - split.zip")
	res, err := SplitArchive(src, archive, []PageRange{{From: 1, To: 2}, {From: 4, To: 4}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Pages != 3 || len(res.Entries) != 2 || res.Bytes <= 0 {
		t.Fatalf("result = %+v, want 2 entries and 3 pages", res)
	}
	if got, want := res.Entries[0], "report - pages 1-2.pdf"; got != want {
		t.Errorf("first entry = %q, want %q", got, want)
	}
	if got, want := res.Entries[1], "report - page 004.pdf"; got != want {
		t.Errorf("second entry = %q, want %q", got, want)
	}

	zr, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	if len(zr.File) != 2 {
		t.Fatalf("archive has %d entries, want 2", len(zr.File))
	}
	wants := [][]string{{"First", "Second"}, {"Fourth"}}
	for i, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range wants[i] {
			if !bytes.Contains(data, []byte(text)) {
				t.Errorf("entry %q lost page text %q", f.Name, text)
			}
		}
		d, err := parseDocument(data, f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := len(d.Pages()), len(wants[i]); got != want {
			t.Errorf("entry %q has %d pages, want %d", f.Name, got, want)
		}
	}
}

func TestSplitArchiveDeduplicatesEntryNames(t *testing.T) {
	src := writeTemp(t, "report.pdf", makeClassicPDF("Only"))
	archive := filepath.Join(t.TempDir(), "split.zip")
	res, err := SplitArchive(src, archive, []PageRange{{From: 1, To: 1}, {From: 1, To: 1}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := res.Entries[0], "report - page 001.pdf"; got != want {
		t.Errorf("first entry = %q, want %q", got, want)
	}
	if got, want := res.Entries[1], "report - page 001 (2).pdf"; got != want {
		t.Errorf("duplicate entry = %q, want %q", got, want)
	}
}

func TestSplitArchiveRefusesSourceOverwrite(t *testing.T) {
	src := writeTemp(t, "report.pdf", makeClassicPDF("Only"))
	if _, err := SplitArchive(src, src, PageRanges(1), nil); err == nil {
		t.Fatal("SplitArchive accepted its own source as the archive")
	}
}

func TestSplitArchiveInvalidRangeLeavesNoFile(t *testing.T) {
	src := writeTemp(t, "report.pdf", makeClassicPDF("Only"))
	archive := filepath.Join(t.TempDir(), "split.zip")
	if _, err := SplitArchive(src, archive, []PageRange{{From: 1, To: 2}}, nil); err == nil {
		t.Fatal("SplitArchive accepted a range past the last page")
	}
	if _, err := os.Stat(archive); !os.IsNotExist(err) {
		t.Fatalf("invalid split left an archive behind: %v", err)
	}
}

func TestSplitRejectsPageOutsideDocument(t *testing.T) {
	src := writeTemp(t, "report.pdf", makeClassicPDF("Only"))
	dir := t.TempDir()
	if _, err := Split(src, dir, []PageRange{{1, 2}}, nil); err == nil {
		t.Fatal("Split accepted a range past the last page")
	}
}

func TestSplitRejectsEmptyOutputFolder(t *testing.T) {
	src := writeTemp(t, "report.pdf", makeClassicPDF("Only"))
	file := filepath.Join(t.TempDir(), "not-a-folder")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Split(src, file, PageRanges(1), nil); err == nil {
		t.Fatal("Split accepted a file as its output folder")
	}
}

// --- Fuzz smoke ---------------------------------------------------------

func FuzzParseDoesNotPanic(f *testing.F) {
	f.Add(makeClassicPDF("One", "Two"))
	f.Add(makeObjectStreamPDF("Fuzz"))
	f.Add([]byte("%PDF-1.7\nstartxref\n1\n%%EOF"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = parseDocument(data, "fuzz.pdf")
	})
}

func BenchmarkMerge100Pages(b *testing.B) {
	texts := make([]string, 100)
	for i := range texts {
		texts[i] = fmt.Sprintf("Benchmark page %d", i+1)
	}
	fixture := makeClassicPDF(texts...)
	dir := b.TempDir()
	var inputs []string
	for i := 0; i < 3; i++ {
		path := filepath.Join(dir, fmt.Sprintf("input-%d.pdf", i+1))
		if err := os.WriteFile(path, fixture, 0o600); err != nil {
			b.Fatal(err)
		}
		inputs = append(inputs, path)
	}
	out := filepath.Join(dir, "merged.pdf")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Merge(inputs, out, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func TestSafeFileStem(t *testing.T) {
	if got := safeFileStem(`a:b/c\*?"<>|`); strings.ContainsAny(got, `:/\*?"<>|`) {
		t.Errorf("safeFileStem kept an invalid character: %q", got)
	}
	long := strings.Repeat("é", 300)
	got := safeFileStem(long)
	if len(got) > 180 {
		t.Errorf("safeFileStem kept %d bytes, want at most 180", len(got))
	}
	if !utf8.ValidString(got) {
		t.Errorf("safeFileStem split a UTF-8 rune: %q", got)
	}
}

func BenchmarkSplitArchive(b *testing.B) {
	texts := make([]string, 12)
	for i := range texts {
		texts[i] = fmt.Sprintf("Split benchmark page %d", i+1)
	}
	src := filepath.Join(b.TempDir(), "input.pdf")
	if err := os.WriteFile(src, makeClassicPDF(texts...), 0o600); err != nil {
		b.Fatal(err)
	}
	out := filepath.Join(b.TempDir(), "split.zip")
	ranges := []PageRange{{From: 1, To: 3}, {From: 5, To: 5}, {From: 8, To: 12}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := SplitArchive(src, out, ranges, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func TestInheritedPageValuesAreShared(t *testing.T) {
	d, err := parseDocument(makeClassicPDF("One", "Two", "Three"), "fixture.pdf")
	if err != nil {
		t.Fatal(err)
	}
	pages := d.Pages()
	resources, ok := pages[0].Dict["Resources"].(Ref)
	if !ok {
		t.Fatalf("inherited Resources is %T, want a shared reference", pages[0].Dict["Resources"])
	}
	mediaBox, ok := pages[0].Dict["MediaBox"].(Ref)
	if !ok {
		t.Fatalf("inherited MediaBox is %T, want a shared reference", pages[0].Dict["MediaBox"])
	}
	for i := 1; i < len(pages); i++ {
		if got := pages[i].Dict["Resources"]; got != resources {
			t.Errorf("page %d Resources = %v, want %v", i+1, got, resources)
		}
		if got := pages[i].Dict["MediaBox"]; got != mediaBox {
			t.Errorf("page %d MediaBox = %v, want %v", i+1, got, mediaBox)
		}
	}
	if _, err := d.Resolve(resources); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Resolve(mediaBox); err != nil {
		t.Fatal(err)
	}
}
