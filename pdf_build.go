package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// mergeWriterPool reuses the output's 64 KiB buffer across PDF and ZIP
// writes. The pool holds only the buffer; release drops the file reference.
var mergeWriterPool = sync.Pool{
	New: func() any {
		return bufio.NewWriterSize(io.Discard, 64*1024)
	},
}

func acquireBufferedWriter(w io.Writer) *bufio.Writer {
	buffered := mergeWriterPool.Get().(*bufio.Writer)
	buffered.Reset(w)
	return buffered
}

func releaseBufferedWriter(buffered *bufio.Writer) {
	buffered.Reset(io.Discard)
	mergeWriterPool.Put(buffered)
}

type builder struct {
	objects map[int]Value
	next    int
	root    Ref
	info    Ref
}

func newBuilder(capacity int) *builder {
	if capacity < 1 {
		capacity = 1
	}
	return &builder{objects: make(map[int]Value, capacity), next: 1}
}

func (b *builder) alloc() Ref {
	ref := Ref{Num: b.next, Gen: 0}
	b.next++
	return ref
}

func (b *builder) set(ref Ref, value Value) {
	b.objects[ref.Num] = value
}

// pageJob is one page to copy to an output, identified by its source
// document and zero-based page index.
type pageJob struct {
	doc   *Document
	index int
}

type objectKey struct {
	doc *Document
	num int
}

// exporter copies a subset of pages and all objects they reference into a
// new document. Page tree parents are replaced, so pages from several files
// can share one new tree.
type exporter struct {
	b     *builder
	pages []pageJob

	pageRefs map[objectKey]Ref
	refs     map[objectKey]Ref
}

const maxImportDepth = 256

// pageDecorator adds content to a copied page before it is stored.
type pageDecorator func(job pageJob, page Dict, b *builder) error

func buildMerged(jobs []pageJob, onPage func(done, total int)) (*builder, error) {
	return buildMergedWith(jobs, onPage, nil)
}

func buildMergedWith(jobs []pageJob, onPage func(done, total int), decorate pageDecorator) (*builder, error) {
	if len(jobs) == 0 {
		return nil, fmt.Errorf("no pages to write")
	}
	// Callers group pages by document. Count each document once without a
	// map; if a future caller interleaves documents this only overestimates
	// the builder's capacity hint, never its correctness.
	objectHint := len(jobs) + 3
	var previous *Document
	for _, job := range jobs {
		if job.doc != previous {
			objectHint += len(job.doc.xref)
			previous = job.doc
		}
	}
	if objectHint > 2_000_000 {
		objectHint = 2_000_000
	}
	b := newBuilder(objectHint)
	ex := &exporter{
		b:        b,
		pages:    jobs,
		pageRefs: make(map[objectKey]Ref, len(jobs)),
		refs:     make(map[objectKey]Ref, objectHint),
	}

	catalogRef := b.alloc()
	pagesRef := b.alloc()

	// Allocate every page before importing resources, so links from one page
	// to another can point at the final page object.
	pageRefs := make([]Ref, len(jobs))
	for i, job := range jobs {
		pageRefs[i] = b.alloc()
		if job.index < 0 || job.index >= len(job.doc.pages) {
			return nil, fmt.Errorf("%w: page index out of range", ErrCorrupt)
		}
		page := job.doc.pages[job.index]
		if page.HasRef {
			key := objectKey{job.doc, page.Ref.Num}
			if _, exists := ex.pageRefs[key]; !exists {
				ex.pageRefs[key] = pageRefs[i]
			}
		}
	}

	kids := make(Array, 0, len(jobs))
	for i, job := range jobs {
		page := job.doc.pages[job.index]
		out := make(Dict, len(page.Dict)+1)
		for key, value := range page.Dict {
			if key == "Parent" {
				continue
			}
			converted, err := ex.importValue(job.doc, value, 0)
			if err != nil {
				return nil, fmt.Errorf("%s page %d: %w", job.doc.name, job.index+1, err)
			}
			out[key] = converted
		}
		out["Type"] = Name("Page")
		out["Parent"] = boxedRef(pagesRef.Num, pagesRef.Gen)
		if decorate != nil {
			if err := decorate(job, out, b); err != nil {
				return nil, fmt.Errorf("%s page %d: %w", job.doc.name, job.index+1, err)
			}
		}
		b.set(pageRefs[i], out)
		kids = append(kids, boxedRef(pageRefs[i].Num, pageRefs[i].Gen))
		if onPage != nil {
			onPage(i+1, len(jobs))
		}
	}

	b.set(pagesRef, Dict{
		"Type":  Name("Pages"),
		"Kids":  kids,
		"Count": Number(len(jobs)),
	})
	b.set(catalogRef, Dict{
		"Type":  Name("Catalog"),
		"Pages": pagesRef,
	})
	infoRef := b.alloc()
	b.set(infoRef, Dict{
		"Producer": String{Bytes: []byte("Pedeef")},
		"Creator":  String{Bytes: []byte("Pedeef")},
	})
	b.root = catalogRef
	b.info = infoRef
	return b, nil
}

func (ex *exporter) importValue(doc *Document, v Value, depth int) (Value, error) {
	if depth > maxImportDepth {
		return nil, fmt.Errorf("%w: object graph is too deep", ErrCorrupt)
	}
	switch x := v.(type) {
	case nil:
		return Null{}, nil
	case Null, Bool, Number, Name:
		return x, nil
	case String:
		return x, nil
	case Array:
		out := make(Array, len(x))
		for i, item := range x {
			converted, err := ex.importValue(doc, item, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = converted
		}
		return out, nil
	case Dict:
		out := make(Dict, len(x))
		for key, item := range x {
			converted, err := ex.importValue(doc, item, depth+1)
			if err != nil {
				return nil, err
			}
			out[key] = converted
		}
		return out, nil
	case Stream:
		// /Length is written from the stream data, and most content streams
		// have no other entries. Leave the dictionary nil until a key needs
		// copying so those streams do not allocate an empty map each.
		var out Dict
		for key, item := range x.Dict {
			if key == "Length" {
				continue
			}
			if out == nil {
				out = make(Dict, len(x.Dict))
			}
			converted, err := ex.importValue(doc, item, depth+1)
			if err != nil {
				return nil, err
			}
			out[key] = converted
		}
		return Stream{Dict: out, Data: x.Data}, nil
	case Ref:
		return ex.importRef(doc, x, depth+1)
	default:
		return nil, fmt.Errorf("%w: cannot copy %T", ErrCorrupt, v)
	}
}

func (ex *exporter) importRef(doc *Document, ref Ref, depth int) (Value, error) {
	if depth > maxImportDepth {
		return nil, fmt.Errorf("%w: object graph is too deep", ErrCorrupt)
	}
	// A reference to a page in this document either points at a page that
	// is part of this output, or at a page that is not. The latter must not
	// drag the rest of the source document into the output.
	if _, isPage := doc.PageIndexByRef(ref.Num); isPage {
		if dest, ok := ex.pageRefs[objectKey{doc, ref.Num}]; ok {
			return boxedRef(dest.Num, dest.Gen), nil
		}
		return Null{}, nil
	}
	key := objectKey{doc, ref.Num}
	if dest, ok := ex.refs[key]; ok {
		return boxedRef(dest.Num, dest.Gen), nil
	}
	dest := ex.b.alloc()
	ex.refs[key] = dest // reserve before descending, so cycles terminate
	value, err := doc.Object(ref.Num)
	if err != nil {
		return nil, err
	}
	converted, err := ex.importValue(doc, value, depth+1)
	if err != nil {
		return nil, err
	}
	ex.b.set(dest, converted)
	return boxedRef(dest.Num, dest.Gen), nil
}

func (b *builder) writeTo(path string) (int64, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(dir, ".pedeef-*.tmp")
	if err != nil {
		return 0, err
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
	cw := &countingWriter{w: buffered}
	if err := b.writePDF(cw); err != nil {
		return 0, err
	}
	if err := buffered.Flush(); err != nil {
		return 0, err
	}
	if err := tmp.Sync(); err != nil {
		return 0, err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return 0, err
	}
	success = true
	return cw.n, nil
}

type countingWriter struct {
	w io.Writer
	n int64
	// scratch formats numbers, names, and hex strings into one fixed buffer
	// reused for the whole document, keeping temporary values off the heap.
	scratch [512]byte
}

func (w *countingWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.n += int64(n)
	return n, err
}

func (w *countingWriter) WriteString(s string) (int, error) {
	var n int
	var err error
	if sw, ok := w.w.(io.StringWriter); ok {
		n, err = sw.WriteString(s)
	} else {
		n, err = io.WriteString(w.w, s)
	}
	w.n += int64(n)
	return n, err
}

func (b *builder) writePDF(cw *countingWriter) error {
	if b.root.Num == 0 || b.info.Num == 0 {
		return fmt.Errorf("pdf: document roots are missing")
	}
	if err := cw.writeString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n"); err != nil {
		return err
	}
	// Small and medium documents keep the xref offset table on the stack;
	// only very large outputs allocate it.
	var localOffsets [2048]int64
	offsets := localOffsets[:]
	if b.next > len(localOffsets) {
		offsets = make([]int64, b.next)
	} else {
		offsets = localOffsets[:b.next]
	}
	for id := 1; id < b.next; id++ {
		value, ok := b.objects[id]
		if !ok {
			return fmt.Errorf("pdf: object %d is missing", id)
		}
		offsets[id] = cw.n
		if err := cw.writeInt(id); err != nil {
			return err
		}
		if err := cw.writeString(" 0 obj\n"); err != nil {
			return err
		}
		if err := writeValue(cw, value); err != nil {
			return fmt.Errorf("pdf: object %d: %w", id, err)
		}
		if err := cw.writeString("\nendobj\n"); err != nil {
			return err
		}
	}
	xrefAt := cw.n
	if err := cw.writeString("xref\n0 "); err != nil {
		return err
	}
	if err := cw.writeInt(b.next); err != nil {
		return err
	}
	if err := cw.writeString("\n0000000000 65535 f \n"); err != nil {
		return err
	}
	for id := 1; id < b.next; id++ {
		if offsets[id] > 9_999_999_999 {
			return fmt.Errorf("pdf: document is too large for a classic cross-reference table")
		}
		if err := cw.writePaddedInt(offsets[id], 10); err != nil {
			return err
		}
		if err := cw.writeString(" 00000 n \n"); err != nil {
			return err
		}
	}
	if err := cw.writeString("trailer\n<< /Size "); err != nil {
		return err
	}
	if err := cw.writeInt(b.next); err != nil {
		return err
	}
	if err := cw.writeString(" /Root "); err != nil {
		return err
	}
	if err := cw.writeRef(b.root); err != nil {
		return err
	}
	if err := cw.writeString(" /Info "); err != nil {
		return err
	}
	if err := cw.writeRef(b.info); err != nil {
		return err
	}
	if err := cw.writeString(" >>\nstartxref\n"); err != nil {
		return err
	}
	if err := cw.writeInt64(xrefAt); err != nil {
		return err
	}
	return cw.writeString("\n%%EOF\n")
}

func (w *countingWriter) writeString(s string) error {
	_, err := w.WriteString(s)
	return err
}

func (w *countingWriter) writeBytes(p []byte) error {
	_, err := w.Write(p)
	return err
}

func (w *countingWriter) writeInt(n int) error {
	b := strconv.AppendInt(w.scratch[:0], int64(n), 10)
	return w.writeBytes(b)
}

func (w *countingWriter) writeInt64(n int64) error {
	b := strconv.AppendInt(w.scratch[:0], n, 10)
	return w.writeBytes(b)
}

func (w *countingWriter) writePaddedInt(n int64, width int) error {
	b := strconv.AppendInt(w.scratch[:0], n, 10)
	if pad := width - len(b); pad > 0 {
		const zeros = "0000000000000000000"
		for pad > 0 {
			n := pad
			if n > len(zeros) {
				n = len(zeros)
			}
			if err := w.writeString(zeros[:n]); err != nil {
				return err
			}
			pad -= n
		}
	}
	return w.writeBytes(b)
}

func (w *countingWriter) writeFloat(f float64) error {
	b := strconv.AppendFloat(w.scratch[:0], f, 'f', -1, 64)
	return w.writeBytes(b)
}

func (w *countingWriter) writeRef(ref Ref) error {
	if err := w.writeInt(ref.Num); err != nil {
		return err
	}
	if err := w.writeString(" "); err != nil {
		return err
	}
	if err := w.writeInt(ref.Gen); err != nil {
		return err
	}
	return w.writeString(" R")
}

func writeValue(w *countingWriter, v Value) error {
	switch x := v.(type) {
	case nil, Null:
		return w.writeString("null")
	case Bool:
		if x {
			return w.writeString("true")
		}
		return w.writeString("false")
	case Number:
		f := float64(x)
		if f == 0 {
			return w.writeString("0")
		}
		return w.writeFloat(f)
	case Name:
		return w.writeName(string(x))
	case String:
		return w.writeHexString(x.Bytes)
	case Array:
		if err := w.writeString("["); err != nil {
			return err
		}
		for i, item := range x {
			if i > 0 {
				if err := w.writeString(" "); err != nil {
					return err
				}
			}
			if err := writeValue(w, item); err != nil {
				return err
			}
		}
		return w.writeString("]")
	case Dict:
		return w.writeDict(x)
	case Ref:
		return w.writeRef(x)
	case Stream:
		if err := w.writeStreamDict(x.Dict, len(x.Data)); err != nil {
			return err
		}
		if err := w.writeString("\nstream\n"); err != nil {
			return err
		}
		if err := w.writeBytes(x.Data); err != nil {
			return err
		}
		return w.writeString("\nendstream")
	default:
		return fmt.Errorf("cannot serialize %T", v)
	}
}

const maxInlineDictKeys = 16

func (w *countingWriter) writeDict(d Dict) error {
	var stackKeys [maxInlineDictKeys]string
	keys := stackKeys[:0]
	if len(d) <= maxInlineDictKeys {
		for key := range d {
			keys = append(keys, key)
		}
	} else {
		keys = make([]string, 0, len(d))
		for key := range d {
			keys = append(keys, key)
		}
	}
	sortKeys(keys)
	if err := w.writeString("<<"); err != nil {
		return err
	}
	for _, key := range keys {
		if err := w.writeString(" "); err != nil {
			return err
		}
		if err := w.writeName(key); err != nil {
			return err
		}
		if err := w.writeString(" "); err != nil {
			return err
		}
		if err := writeValue(w, d[key]); err != nil {
			return err
		}
	}
	return w.writeString(" >>")
}

func (w *countingWriter) writeStreamDict(d Dict, length int) error {
	var stackKeys [maxInlineDictKeys]string
	keys := stackKeys[:0]
	if len(d) <= maxInlineDictKeys {
		for key := range d {
			if key != "Length" {
				keys = append(keys, key)
			}
		}
	} else {
		keys = make([]string, 0, len(d))
		for key := range d {
			if key != "Length" {
				keys = append(keys, key)
			}
		}
	}
	sortKeys(keys)
	if err := w.writeString("<<"); err != nil {
		return err
	}
	for _, key := range keys {
		if err := w.writeString(" "); err != nil {
			return err
		}
		if err := w.writeName(key); err != nil {
			return err
		}
		if err := w.writeString(" "); err != nil {
			return err
		}
		if err := writeValue(w, d[key]); err != nil {
			return err
		}
	}
	if err := w.writeString(" /Length "); err != nil {
		return err
	}
	if err := w.writeInt(length); err != nil {
		return err
	}
	return w.writeString(" >>")
}

// sortKeys is a small insertion sort so that dictionaries up to
// maxInlineDictKeys sort on the caller's stack without an allocation.
func sortKeys(keys []string) {
	for i := 1; i < len(keys); i++ {
		key := keys[i]
		j := i - 1
		for j >= 0 && keys[j] > key {
			keys[j+1] = keys[j]
			j--
		}
		keys[j+1] = key
	}
}

func (w *countingWriter) writeName(name string) error {
	if err := w.writeString("/"); err != nil {
		return err
	}
	buf := w.scratch[:0]
	flush := func() error {
		if len(buf) == 0 {
			return nil
		}
		if err := w.writeBytes(buf); err != nil {
			return err
		}
		buf = w.scratch[:0]
		return nil
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c <= 0x20 || c >= 0x7f || c == '#' || delimiter[c] {
			if len(buf)+3 > len(w.scratch) {
				if err := flush(); err != nil {
					return err
				}
			}
			buf = append(buf, '#', hexDigits[c>>4], hexDigits[c&0x0f])
			continue
		}
		if len(buf) == len(w.scratch) {
			if err := flush(); err != nil {
				return err
			}
		}
		buf = append(buf, c)
	}
	return flush()
}

func (w *countingWriter) writeHexString(b []byte) error {
	if err := w.writeString("<"); err != nil {
		return err
	}
	for len(b) > 0 {
		n := len(b)
		if max := len(w.scratch) / 2; n > max {
			n = max
		}
		buf := w.scratch[:0]
		for _, c := range b[:n] {
			buf = append(buf, hexDigits[c>>4], hexDigits[c&0x0f])
		}
		if err := w.writeBytes(buf); err != nil {
			return err
		}
		b = b[n:]
	}
	return w.writeString(">")
}

const hexDigits = "0123456789ABCDEF"
