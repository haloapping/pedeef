package main

import (
	"bytes"
	"fmt"
	"os"
)

// Info describes a document for display without keeping it in memory.
type Info struct {
	Pages   int
	Version string
}

// Page is one page of a document, with the attributes inherited from its
// page tree already materialized in Dict.
type Page struct {
	Ref    Ref
	HasRef bool
	Dict   Dict
}

type xrefEntry struct {
	kind   byte // 0 free, 1 file offset, 2 object stream
	offset int
	gen    int
	objStm int
	index  int
}

// Document is a parsed PDF. Page streams stay encoded; only the
// cross-reference and object streams used to navigate the file are decoded.
type Document struct {
	data    []byte
	name    string
	version string

	xref    map[int]xrefEntry
	trailer Dict

	cache   map[int]Value
	objStms map[int]map[int]Value

	pages     []Page
	pageByRef map[int]int

	resolvingLength map[int]bool
	names           map[string]Value

	synthetic     map[int]Value
	nextSynthetic int
}

// Open reads and validates a PDF from disk.
func Open(path string) (*Document, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	d, err := parseDocument(data, path)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// Inspect opens a document and reports its page count.
func Inspect(path string) (Info, error) {
	d, err := Open(path)
	if err != nil {
		return Info{}, err
	}
	return Info{Pages: len(d.pages), Version: d.version}, nil
}

// parseDocument parses PDF data. name is used in error messages only.
func parseDocument(data []byte, name string) (*Document, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: %s is empty", ErrCorrupt, name)
	}
	header := bytes.Index(data[:min(len(data), 1024)], []byte("%PDF-"))
	if header < 0 {
		return nil, fmt.Errorf("%w: %s has no PDF header", ErrCorrupt, name)
	}
	version := "unknown"
	if header+8 <= len(data) {
		version = string(data[header+5 : header+8])
	}
	d := &Document{
		data:            data,
		name:            name,
		version:         version,
		xref:            map[int]xrefEntry{},
		cache:           map[int]Value{},
		objStms:         map[int]map[int]Value{},
		pageByRef:       map[int]int{},
		resolvingLength: map[int]bool{},
		names:           make(map[string]Value, 64),
	}
	start, err := d.startXref()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if err := d.loadXref(start, map[int]bool{}); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if enc, ok := d.trailer["Encrypt"]; ok {
		if _, isNull := enc.(Null); !isNull && enc != nil {
			return nil, fmt.Errorf("%w: %s", ErrEncrypted, name)
		}
	}
	if _, ok := d.trailer["Root"]; !ok {
		return nil, fmt.Errorf("%w: %s has no document catalog", ErrCorrupt, name)
	}
	if err := d.loadPages(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(d.pages) == 0 {
		return nil, fmt.Errorf("%w: %s has no pages", ErrCorrupt, name)
	}
	return d, nil
}

func (d *Document) startXref() (int, error) {
	idx := bytes.LastIndex(d.data, []byte("startxref"))
	if idx < 0 {
		return 0, fmt.Errorf("%w: missing startxref", ErrCorrupt)
	}
	p := newParserWithNames(d.data, d.names)
	p.pos = idx + len("startxref")
	p.skipSpace()
	n, ok := p.integer()
	if !ok {
		return 0, fmt.Errorf("%w: invalid startxref", ErrCorrupt)
	}
	if n < 0 || n >= len(d.data) {
		return 0, fmt.Errorf("%w: startxref points outside the file", ErrCorrupt)
	}
	return n, nil
}

func (d *Document) setEntry(num int, e xrefEntry) {
	if _, exists := d.xref[num]; exists {
		return // a newer section already described this object
	}
	d.xref[num] = e
}

func (d *Document) setFree(num int) {
	if _, exists := d.xref[num]; !exists {
		d.xref[num] = xrefEntry{kind: 0}
	}
}

func (d *Document) mergeTrailer(t Dict) {
	if d.trailer == nil {
		d.trailer = Dict{}
	}
	for k, v := range t {
		if _, exists := d.trailer[k]; !exists {
			d.trailer[k] = v
		}
	}
}

type xrefSection struct {
	entries []struct {
		num int
		e   xrefEntry
	}
	free []int
}

func (d *Document) preallocXref(n int) {
	if len(d.xref) != 0 || n <= 0 {
		return
	}
	if n > 65_536 {
		n = 65_536
	}
	d.xref = make(map[int]xrefEntry, n)
}

func (d *Document) loadXref(offset int, seen map[int]bool) error {
	if offset < 0 || offset >= len(d.data) {
		return fmt.Errorf("%w: cross-reference offset %d is outside the file", ErrCorrupt, offset)
	}
	if seen[offset] {
		return fmt.Errorf("%w: cross-reference loop", ErrCorrupt)
	}
	seen[offset] = true

	p := newParserWithNames(d.data, d.names)
	p.pos = offset
	p.skipSpace()
	if p.keyword("xref") {
		trailer, err := d.parseXrefTable(p)
		if err != nil {
			return err
		}
		d.mergeTrailer(trailer)
		if xs, ok := trailer["XRefStm"]; ok {
			if xsOffset, ok := Int(xs); ok {
				xsTrailer, err := d.readXrefStream(xsOffset)
				if err != nil {
					return err
				}
				d.mergeTrailer(xsTrailer)
			}
		}
		prev, err := d.prevOffset(trailer)
		if err != nil {
			return err
		}
		if prev >= 0 {
			return d.loadXref(prev, seen)
		}
		return nil
	}

	trailer, err := d.readXrefStream(offset)
	if err != nil {
		return err
	}
	d.mergeTrailer(trailer)
	prev, err := d.prevOffset(trailer)
	if err != nil {
		return err
	}
	if prev >= 0 {
		return d.loadXref(prev, seen)
	}
	return nil
}

func (d *Document) prevOffset(trailer Dict) (int, error) {
	v, ok := trailer["Prev"]
	if !ok {
		return -1, nil
	}
	n, ok := Int(v)
	if !ok || n < 0 || n >= len(d.data) {
		return -1, fmt.Errorf("%w: invalid /Prev offset", ErrCorrupt)
	}
	return n, nil
}

func (d *Document) parseXrefTable(p *parser) (Dict, error) {
	for {
		p.skipSpace()
		if p.pos >= len(d.data) {
			return nil, p.errf("unterminated cross-reference table")
		}
		if p.keyword("trailer") {
			break
		}
		start, ok := p.integer()
		if !ok {
			return nil, p.errf("expected cross-reference subsection start")
		}
		count, ok := p.integer()
		if !ok || count < 0 || count > 10_000_000 {
			return nil, p.errf("invalid cross-reference subsection count")
		}
		if start < 0 || start+count > 100_000_000 {
			return nil, p.errf("cross-reference subsection out of range")
		}
		d.preallocXref(count)
		for i := 0; i < count; i++ {
			p.skipSpace()
			objOffset, ok := p.integer()
			if !ok {
				return nil, p.errf("expected cross-reference offset")
			}
			p.skipSpace()
			gen, ok := p.integer()
			if !ok {
				return nil, p.errf("expected cross-reference generation")
			}
			p.skipSpace()
			if p.pos >= len(d.data) {
				return nil, p.errf("truncated cross-reference entry")
			}
			status := d.data[p.pos]
			p.pos++
			num := start + i
			switch status {
			case 'n':
				if objOffset < 0 || objOffset >= len(d.data) {
					return nil, p.errf("cross-reference offset %d is outside the file", objOffset)
				}
				d.setEntry(num, xrefEntry{kind: 1, offset: objOffset, gen: gen})
			case 'f':
				d.setFree(num)
			default:
				return nil, p.errf("invalid cross-reference entry %q", status)
			}
		}
	}
	p.skipSpace()
	v, err := p.parseValue()
	if err != nil {
		return nil, err
	}
	dict, ok := v.(Dict)
	if !ok {
		return nil, p.errf("trailer is not a dictionary")
	}
	return dict, nil
}

// readXrefStream parses an xref stream and adds the entries it describes.
func (d *Document) readXrefStream(offset int) (Dict, error) {
	v, err := parseIndirect(d.data, offset, nil, d.names)
	if err != nil {
		return nil, fmt.Errorf("cross-reference stream: %w", err)
	}
	stream, ok := v.(Stream)
	if !ok {
		return nil, fmt.Errorf("%w: cross-reference object is not a stream", ErrCorrupt)
	}
	if typ, _ := stream.Dict["Type"].(Name); typ != "" && typ != "XRef" {
		return nil, fmt.Errorf("%w: cross-reference stream has type %s", ErrCorrupt, typ)
	}
	data, err := d.decodeStream(stream)
	if err != nil {
		return nil, err
	}
	wVal, err := d.AsArray(stream.Dict["W"])
	if err != nil || len(wVal) != 3 {
		return nil, fmt.Errorf("%w: cross-reference stream /W", ErrCorrupt)
	}
	var widths [3]int
	total := 0
	for i, v := range wVal {
		n, ok := Int(v)
		if !ok || n < 0 || n > 8 {
			return nil, fmt.Errorf("%w: cross-reference stream /W", ErrCorrupt)
		}
		widths[i] = n
		total += n
	}
	if total == 0 {
		return nil, fmt.Errorf("%w: empty cross-reference stream row", ErrCorrupt)
	}
	size := 0
	if n, ok := Int(stream.Dict["Size"]); ok {
		size = n
	}
	if size <= 0 || size > 100_000_000 {
		return nil, fmt.Errorf("%w: cross-reference stream /Size", ErrCorrupt)
	}
	index := []int{0, size}
	if raw, ok := stream.Dict["Index"]; ok {
		arr, err := d.AsArray(raw)
		if err != nil || len(arr)%2 != 0 {
			return nil, fmt.Errorf("%w: cross-reference stream /Index", ErrCorrupt)
		}
		index = index[:0]
		for _, v := range arr {
			n, ok := Int(v)
			if !ok || n < 0 {
				return nil, fmt.Errorf("%w: cross-reference stream /Index", ErrCorrupt)
			}
			index = append(index, n)
		}
	}
	want := 0
	for i := 0; i+1 < len(index); i += 2 {
		want += index[i+1]
	}
	if want <= 0 || want > 100_000_000 {
		return nil, fmt.Errorf("%w: cross-reference stream has too many entries", ErrCorrupt)
	}
	if len(data) < want*total {
		return nil, fmt.Errorf("%w: truncated cross-reference stream", ErrCorrupt)
	}
	d.preallocXref(size)
	row := func(off int, width int) int {
		n := 0
		for i := 0; i < width; i++ {
			n = n<<8 | int(data[off+i])
		}
		return n
	}
	pos := 0
	for i := 0; i+1 < len(index); i += 2 {
		start, count := index[i], index[i+1]
		if count < 0 || start+count > size+1_000_000 {
			return nil, fmt.Errorf("%w: cross-reference stream index out of range", ErrCorrupt)
		}
		for j := 0; j < count; j++ {
			typ := 1
			if widths[0] > 0 {
				typ = row(pos, widths[0])
			}
			f2 := row(pos+widths[0], widths[1])
			f3 := row(pos+widths[0]+widths[1], widths[2])
			num := start + j
			switch typ {
			case 0:
				d.setFree(num)
			case 1:
				if f2 < 0 || f2 >= len(d.data) {
					return nil, fmt.Errorf("%w: cross-reference offset outside the file", ErrCorrupt)
				}
				d.setEntry(num, xrefEntry{kind: 1, offset: f2, gen: f3})
			case 2:
				d.setEntry(num, xrefEntry{kind: 2, objStm: f2, index: f3})
			default:
				// Unknown entry types are reserved; skipping is correct.
			}
			pos += total
		}
	}
	return stream.Dict, nil
}

// Resolve follows indirect references until a direct value is reached.
func (d *Document) Resolve(v Value) (Value, error) {
	for depth := 0; depth < 100; depth++ {
		ref, ok := v.(Ref)
		if !ok {
			return v, nil
		}
		next, err := d.Object(ref.Num)
		if err != nil {
			return nil, err
		}
		v = next
	}
	return nil, fmt.Errorf("%w: reference chain is too long", ErrCorrupt)
}

// Object returns object num, parsing it on first use. A reference to a free
// object resolves to null as the PDF specification requires.
func (d *Document) Object(num int) (Value, error) {
	if v, ok := d.cache[num]; ok {
		return v, nil
	}
	if v, ok := d.synthetic[num]; ok {
		return v, nil
	}
	ent, ok := d.xref[num]
	if !ok {
		return nil, fmt.Errorf("%w: object %d is missing from the cross-reference table", ErrCorrupt, num)
	}
	switch ent.kind {
	case 0:
		d.cache[num] = Null{}
		return Null{}, nil
	case 1:
		d.cache[num] = nil // guard against a /Length reference to self
		v, err := parseIndirect(d.data, ent.offset, d.lengthOf, d.names)
		if err != nil {
			delete(d.cache, num)
			return nil, fmt.Errorf("object %d: %w", num, err)
		}
		d.cache[num] = v
		return v, nil
	case 2:
		d.cache[num] = nil
		if err := d.loadObjectStream(ent.objStm); err != nil {
			delete(d.cache, num)
			return nil, err
		}
		v, ok := d.objStms[ent.objStm][num]
		if !ok {
			delete(d.cache, num)
			return nil, fmt.Errorf("%w: object %d is missing from its object stream", ErrCorrupt, num)
		}
		d.cache[num] = v
		return v, nil
	default:
		return nil, fmt.Errorf("%w: unknown cross-reference entry for object %d", ErrCorrupt, num)
	}
}

// internValue gives a shared direct value an indirect object number. It lets
// the exporter copy shared inherited resources once per source document
// instead of once per page.
func (d *Document) internValue(v Value) Ref {
	if d.synthetic == nil {
		maxNum := 0
		for num := range d.xref {
			if num > maxNum {
				maxNum = num
			}
		}
		d.synthetic = make(map[int]Value)
		d.nextSynthetic = maxNum + 1
	}
	ref := Ref{Num: d.nextSynthetic}
	d.nextSynthetic++
	d.synthetic[ref.Num] = v
	return ref
}

func (d *Document) lengthOf(ref Ref) (int, bool) {
	if d.resolvingLength[ref.Num] {
		return 0, false
	}
	d.resolvingLength[ref.Num] = true
	defer delete(d.resolvingLength, ref.Num)
	v, err := d.Object(ref.Num)
	if err != nil {
		return 0, false
	}
	n, ok := Int(v)
	return n, ok
}

func (d *Document) loadObjectStream(num int) error {
	if _, ok := d.objStms[num]; ok {
		return nil
	}
	// Mark the stream as being read so that a cycle through object stream
	// references cannot recurse forever.
	d.objStms[num] = nil
	v, err := d.Object(num)
	if err != nil {
		delete(d.objStms, num)
		return fmt.Errorf("object stream %d: %w", num, err)
	}
	stream, ok := v.(Stream)
	if !ok {
		delete(d.objStms, num)
		return fmt.Errorf("%w: object stream %d is not a stream", ErrCorrupt, num)
	}
	data, err := d.decodeStream(stream)
	if err != nil {
		delete(d.objStms, num)
		return fmt.Errorf("object stream %d: %w", num, err)
	}
	n, err := d.AsInt(stream.Dict["N"])
	if err != nil || n < 0 || n > 1_000_000 {
		delete(d.objStms, num)
		return fmt.Errorf("%w: object stream /N", ErrCorrupt)
	}
	first, err := d.AsInt(stream.Dict["First"])
	if err != nil || first < 0 || first > len(data) {
		delete(d.objStms, num)
		return fmt.Errorf("%w: object stream /First", ErrCorrupt)
	}
	hp := newParserWithNames(data, d.names)
	type pair struct{ num, off int }
	pairs := make([]pair, 0, n)
	for i := 0; i < n; i++ {
		objNum, ok := hp.integer()
		if !ok {
			delete(d.objStms, num)
			return fmt.Errorf("%w: object stream header", ErrCorrupt)
		}
		off, ok := hp.integer()
		if !ok || off < 0 || first+off > len(data) {
			delete(d.objStms, num)
			return fmt.Errorf("%w: object stream offset", ErrCorrupt)
		}
		pairs = append(pairs, pair{objNum, off})
	}
	objects := make(map[int]Value, n)
	for _, pair := range pairs {
		p := newParserWithNames(data, d.names)
		p.pos = first + pair.off
		v, err := p.parseValue()
		if err != nil {
			delete(d.objStms, num)
			return fmt.Errorf("object stream %d object %d: %w", num, pair.num, err)
		}
		objects[pair.num] = v
	}
	d.objStms[num] = objects
	return nil
}

var inheritedPageKeys = []string{"Resources", "MediaBox", "CropBox", "Rotate"}

func (d *Document) loadPages() error {
	root, err := d.AsDict(d.trailer["Root"])
	if err != nil {
		return err
	}
	pagesVal, ok := root["Pages"]
	if !ok {
		return fmt.Errorf("%w: document catalog has no /Pages", ErrCorrupt)
	}
	pageHint := 0
	if n, ok := Int(root["Count"]); ok && n > 0 {
		pageHint = n
		if pageHint > 4096 {
			pageHint = 4096
		}
	}
	if pageHint > 0 {
		d.pages = make([]Page, 0, pageHint)
		d.pageByRef = make(map[int]int, pageHint)
	}
	visited := make(map[Ref]bool, pageHint)
	var walk func(v Value, inherited Dict, depth int) error
	walk = func(v Value, inherited Dict, depth int) error {
		if depth > 64 {
			return fmt.Errorf("%w: page tree is too deep", ErrCorrupt)
		}
		ref, hasRef := v.(Ref)
		if hasRef {
			if visited[ref] {
				return fmt.Errorf("%w: page tree contains a cycle", ErrCorrupt)
			}
			visited[ref] = true
		}
		dict, err := d.AsDict(v)
		if err != nil {
			return err
		}
		kidsVal, hasKids := dict["Kids"]
		if hasKids {
			// A page tree often carries one direct Resources dictionary and
			// one page box for every descendant page. Give them references so
			// an output copy is shared by all pages instead of duplicated per
			// page.
			for _, key := range []string{"Resources", "MediaBox", "CropBox"} {
				value, ok := dict[key]
				if !ok || value == nil {
					continue
				}
				if _, isRef := value.(Ref); isRef {
					continue
				}
				if _, isNull := value.(Null); isNull {
					continue
				}
				if key == "Resources" {
					if _, isDict := value.(Dict); !isDict {
						continue
					}
				} else {
					if _, isArray := value.(Array); !isArray {
						continue
					}
				}
				dict[key] = d.internValue(value)
			}
			next := inherited
			copied := false
			for _, key := range inheritedPageKeys {
				if value, ok := dict[key]; ok {
					if _, isNull := value.(Null); !isNull {
						if !copied {
							next = make(Dict, len(inherited)+len(inheritedPageKeys))
							for k, inheritedValue := range inherited {
								next[k] = inheritedValue
							}
							copied = true
						}
						next[key] = value
					}
				}
			}
			kids, err := d.AsArray(kidsVal)
			if err != nil {
				return err
			}
			if len(kids) == 0 {
				return fmt.Errorf("%w: page tree node has no children", ErrCorrupt)
			}
			for _, kid := range kids {
				if err := walk(kid, next, depth+1); err != nil {
					return err
				}
			}
			return nil
		}
		// The page dictionary is private to this document. Materialize inherited
		// attributes in place: copying the map here would allocate once per page
		// and the copy is never observed by the caller.
		for key, value := range inherited {
			if _, exists := dict[key]; !exists {
				dict[key] = value
			}
		}
		if _, ok := dict["MediaBox"]; !ok {
			dict["MediaBox"] = Array{Number(0), Number(0), Number(612), Number(792)}
		}
		if len(d.pages) >= 100_000 {
			return fmt.Errorf("%w: too many pages", ErrUnsupported)
		}
		idx := len(d.pages)
		d.pages = append(d.pages, Page{Ref: ref, HasRef: hasRef, Dict: dict})
		if hasRef {
			if _, exists := d.pageByRef[ref.Num]; !exists {
				d.pageByRef[ref.Num] = idx
			}
		}
		return nil
	}
	if err := walk(pagesVal, Dict{}, 0); err != nil {
		return err
	}
	return nil
}

// Pages returns the document's pages in order. Callers must not modify the
// returned slice or the dictionaries it holds.
func (d *Document) Pages() []Page {
	return d.pages
}

// PageIndexByRef reports the index of a page object in document order.
func (d *Document) PageIndexByRef(num int) (int, bool) {
	i, ok := d.pageByRef[num]
	return i, ok
}
