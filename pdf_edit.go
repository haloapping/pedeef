package main

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// pageGeometry describes the visible page box and rotation. Display coordinates
// have their origin at the bottom-left of the visible page, in points.
type pageGeometry struct {
	X0, Y0, X1, Y1 float64
	Rotate         int
	DisplayW       float64
	DisplayH       float64
}

func geometryOfPage(doc *Document, index int) (pageGeometry, error) {
	if index < 0 || index >= len(doc.pages) {
		return pageGeometry{}, fmt.Errorf("page %d is out of range", index+1)
	}
	page := doc.pages[index]
	box, ok, err := visiblePageBox(doc, page, "CropBox")
	if err != nil {
		return pageGeometry{}, err
	}
	if !ok {
		box, ok, err = visiblePageBox(doc, page, "MediaBox")
		if err != nil {
			return pageGeometry{}, err
		}
	}
	if !ok {
		return pageGeometry{}, fmt.Errorf("%w: page %d has no page box", ErrCorrupt, index+1)
	}
	rotate, err := pageRotation(doc, page)
	if err != nil {
		return pageGeometry{}, err
	}
	g := pageGeometry{X0: box[0], Y0: box[1], X1: box[2], Y1: box[3], Rotate: rotate}
	w, h := box[2]-box[0], box[3]-box[1]
	if w <= 0 || h <= 0 {
		return pageGeometry{}, fmt.Errorf("%w: page %d has an empty page box", ErrCorrupt, index+1)
	}
	if rotate == 90 || rotate == 270 {
		g.DisplayW, g.DisplayH = h, w
	} else {
		g.DisplayW, g.DisplayH = w, h
	}
	return g, nil
}

func visiblePageBox(doc *Document, page Page, key string) ([4]float64, bool, error) {
	v, ok := page.Dict[key]
	if !ok || v == nil {
		return [4]float64{}, false, nil
	}
	resolved, err := doc.Resolve(v)
	if err != nil {
		return [4]float64{}, false, err
	}
	if _, isNull := resolved.(Null); isNull {
		return [4]float64{}, false, nil
	}
	arr, ok := resolved.(Array)
	if !ok || len(arr) != 4 {
		return [4]float64{}, false, fmt.Errorf("%w: page %s is not a four-number box", ErrCorrupt, key)
	}
	var nums [4]float64
	for i, item := range arr {
		resolvedItem, err := doc.Resolve(item)
		if err != nil {
			return [4]float64{}, false, err
		}
		n, ok := AsNumber(resolvedItem)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return [4]float64{}, false, fmt.Errorf("%w: page %s has a non-number", ErrCorrupt, key)
		}
		nums[i] = n
	}
	if nums[0] > nums[2] {
		nums[0], nums[2] = nums[2], nums[0]
	}
	if nums[1] > nums[3] {
		nums[1], nums[3] = nums[3], nums[1]
	}
	return nums, true, nil
}

func pageRotation(doc *Document, page Page) (int, error) {
	v, ok := page.Dict["Rotate"]
	if !ok {
		return 0, nil
	}
	resolved, err := doc.Resolve(v)
	if err != nil {
		return 0, err
	}
	if _, isNull := resolved.(Null); isNull {
		return 0, nil
	}
	n, ok := Int(resolved)
	if !ok {
		return 0, fmt.Errorf("%w: page rotation is not an integer", ErrCorrupt)
	}
	n %= 360
	if n < 0 {
		n += 360
	}
	if n%90 != 0 {
		return 0, fmt.Errorf("%w: page rotation %d is not a multiple of 90", ErrUnsupported, n)
	}
	return n, nil
}

// displayToUser maps display coordinates to the page's user space.
func (g pageGeometry) displayToUser() [6]float64 {
	switch g.Rotate {
	case 90:
		return [6]float64{0, 1, -1, 0, g.X1, g.Y0}
	case 180:
		return [6]float64{-1, 0, 0, -1, g.X1, g.Y1}
	case 270:
		return [6]float64{0, -1, 1, 0, g.X0, g.Y1}
	default:
		return [6]float64{1, 0, 0, 1, g.X0, g.Y0}
	}
}

type overlayKind uint8

const (
	textOverlay overlayKind = iota
	imageOverlay
)

// Overlay is an opaque item drawn above the original page. Coordinates are
// fractions of the visible, rotated page with (0,0) at the top left.
type Overlay struct {
	Page      int
	Kind      overlayKind
	Text      string
	FontSize  float64
	X, Y      float64
	W, H      float64
	ImagePath string
}

// EditResult describes a saved edited document.
type EditResult struct {
	Pages int
	Edits int
	Bytes int64
}

type editOverlayContext struct {
	fontRef Ref
	images  map[string]Ref
}

// ApplyEdits writes a copy of input with overlays added. Original page
// contents and resources are copied unchanged; the overlays are separate
// content streams above them.
func ApplyEdits(input, output string, overlays []Overlay, progress Progress) (EditResult, error) {
	if strings.TrimSpace(output) == "" {
		return EditResult{}, fmt.Errorf("no output file")
	}
	if len(overlays) == 0 {
		return EditResult{}, fmt.Errorf("no edits to save")
	}
	if err := refuseSourceOverwrite(output, []string{input}); err != nil {
		return EditResult{}, err
	}
	report(progress, "Reading PDF", 0, 0)
	doc, err := Open(input)
	if err != nil {
		return EditResult{}, fmt.Errorf("%s: %w", filepath.Base(input), err)
	}
	byPage := make(map[int][]Overlay)
	for _, overlay := range overlays {
		if overlay.Page < 0 || overlay.Page >= len(doc.pages) {
			return EditResult{}, fmt.Errorf("edit page %d is out of range", overlay.Page+1)
		}
		if err := validateOverlay(overlay); err != nil {
			return EditResult{}, err
		}
		byPage[overlay.Page] = append(byPage[overlay.Page], overlay)
	}
	jobs := make([]pageJob, len(doc.pages))
	for i := range doc.pages {
		jobs[i] = pageJob{doc: doc, index: i}
	}
	ctx := &editOverlayContext{images: map[string]Ref{}}
	b, err := buildMergedWith(jobs, func(done, total int) {
		report(progress, "Rendering pages", done, total)
	}, func(job pageJob, page Dict, b *builder) error {
		edits := byPage[job.index]
		if len(edits) == 0 {
			return nil
		}
		g, err := geometryOfPage(job.doc, job.index)
		if err != nil {
			return err
		}
		data, err := pageOverlay(b, page, g, edits, ctx)
		if err != nil {
			return err
		}
		return appendPageContent(b, page, data)
	})
	if err != nil {
		return EditResult{}, err
	}
	report(progress, "Saving PDF", len(jobs), len(jobs))
	n, err := b.writeTo(output)
	if err != nil {
		return EditResult{}, fmt.Errorf("write %s: %w", filepath.Base(output), err)
	}
	return EditResult{Pages: len(jobs), Edits: len(overlays), Bytes: n}, nil
}

func validateOverlay(o Overlay) error {
	if math.IsNaN(o.X) || math.IsNaN(o.Y) || math.IsInf(o.X, 0) || math.IsInf(o.Y, 0) ||
		o.X < 0 || o.X > 1 || o.Y < 0 || o.Y > 1 {
		return fmt.Errorf("an edit is outside the page")
	}
	switch o.Kind {
	case textOverlay:
		if strings.TrimSpace(o.Text) == "" {
			return fmt.Errorf("text edit is empty")
		}
		if o.FontSize <= 0 || math.IsNaN(o.FontSize) || math.IsInf(o.FontSize, 0) || o.FontSize > 500 {
			return fmt.Errorf("text edit has an invalid font size")
		}
		if _, err := encodeWinAnsi(o.Text); err != nil {
			return err
		}
	case imageOverlay:
		if strings.TrimSpace(o.ImagePath) == "" {
			return fmt.Errorf("image edit has no image")
		}
		if o.W <= 0 || o.H <= 0 || o.W > 1 || o.H > 1 ||
			o.X+o.W > 1.001 || o.Y+o.H > 1.001 ||
			math.IsNaN(o.W) || math.IsNaN(o.H) || math.IsInf(o.W, 0) || math.IsInf(o.H, 0) {
			return fmt.Errorf("image edit has an invalid size or position")
		}
	default:
		return fmt.Errorf("unknown edit type")
	}
	return nil
}

func pageOverlay(b *builder, page Dict, g pageGeometry, edits []Overlay, ctx *editOverlayContext) ([]byte, error) {
	resources, err := ensureResourceDict(b, page, "Resources")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	// The q stream before the original content saves the page's default state;
	// this Q restores it before drawing the overlay.
	buf.WriteString("Q\nq\n")
	writeMatrix(&buf, g.displayToUser())
	buf.WriteString(" cm\n")

	fontName := ""
	var xobjects Dict
	for _, edit := range edits {
		if edit.Kind == textOverlay && fontName == "" {
			fonts, err := ensureResourceDictFrom(b, resources, "Font")
			if err != nil {
				return nil, err
			}
			if ctx.fontRef.Num == 0 {
				ctx.fontRef = b.alloc()
				b.set(ctx.fontRef, Dict{
					"Type":     Name("Font"),
					"Subtype":  Name("Type1"),
					"BaseFont": Name("Helvetica"),
					"Encoding": Name("WinAnsiEncoding"),
				})
			}
			fontName = uniqueResourceName(fonts, "PedeefText")
			fonts[fontName] = ctx.fontRef
		}
		if edit.Kind == imageOverlay {
			if xobjects == nil {
				xobjects, err = ensureResourceDictFrom(b, resources, "XObject")
				if err != nil {
					return nil, err
				}
			}
			imgRef, err := ctx.image(b, edit.ImagePath)
			if err != nil {
				return nil, err
			}
			name := uniqueResourceName(xobjects, "PedeefImage")
			xobjects[name] = imgRef
			x := edit.X * g.DisplayW
			y := (1 - edit.Y - edit.H) * g.DisplayH
			w := edit.W * g.DisplayW
			h := edit.H * g.DisplayH
			fmt.Fprintf(&buf, "q\n%s 0 0 %s %s %s cm\n/%s Do\nQ\n",
				numberText(w), numberText(h), numberText(x), numberText(y), name)
			continue
		}
		x := edit.X * g.DisplayW
		top := (1 - edit.Y) * g.DisplayH
		baseline := top - edit.FontSize*0.8
		encoded, err := encodeWinAnsi(edit.Text)
		if err != nil {
			return nil, err
		}
		buf.WriteString("q\n0 0 0 rg\n")
		for _, line := range strings.Split(string(encoded), "\n") {
			if line == "" {
				baseline -= edit.FontSize * 1.2
				continue
			}
			fmt.Fprintf(&buf, "BT\n/%s %s Tf\n1 0 0 1 %s %s Tm\n<%x> Tj\nET\n",
				fontName, numberText(edit.FontSize), numberText(x), numberText(baseline), []byte(line))
			baseline -= edit.FontSize * 1.2
		}
		buf.WriteString("Q\n")
	}
	buf.WriteString("Q\n")
	return buf.Bytes(), nil
}

func ensureResourceDict(b *builder, page Dict, key string) (Dict, error) {
	if existing, ok := builderDict(b, page[key]); ok {
		return existing, nil
	}
	d := Dict{}
	page[key] = d
	return d, nil
}

func ensureResourceDictFrom(b *builder, parent Dict, key string) (Dict, error) {
	if existing, ok := builderDict(b, parent[key]); ok {
		return existing, nil
	}
	d := Dict{}
	parent[key] = d
	return d, nil
}

func builderDict(b *builder, v Value) (Dict, bool) {
	switch x := v.(type) {
	case Dict:
		return x, true
	case Ref:
		if obj, ok := b.objects[x.Num]; ok {
			if d, ok := obj.(Dict); ok {
				return d, true
			}
		}
	}
	return nil, false
}

func uniqueResourceName(d Dict, base string) string {
	for i := 0; ; i++ {
		name := base
		if i > 0 {
			name = base + strconv.Itoa(i)
		}
		if _, exists := d[name]; !exists {
			return name
		}
	}
}

func (ctx *editOverlayContext) image(b *builder, path string) (Ref, error) {
	if ref, ok := ctx.images[path]; ok {
		return ref, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Ref{}, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Ref{}, fmt.Errorf("image %s: %w", filepath.Base(path), err)
	}
	ref, err := embedImage(b, img)
	if err != nil {
		return Ref{}, err
	}
	ctx.images[path] = ref
	return ref, nil
}

func embedImage(b *builder, img image.Image) (Ref, error) {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return Ref{}, fmt.Errorf("image is empty")
	}
	nrgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(nrgba, nrgba.Bounds(), img, bounds.Min, draw.Src)
	rgb := make([]byte, 0, w*h*3)
	alpha := make([]byte, 0, w*h)
	hasAlpha := false
	for y := 0; y < h; y++ {
		row := nrgba.Pix[y*nrgba.Stride : y*nrgba.Stride+w*4]
		for x := 0; x < w; x++ {
			off := x * 4
			rgb = append(rgb, row[off], row[off+1], row[off+2])
			a := row[off+3]
			alpha = append(alpha, a)
			if a != 255 {
				hasAlpha = true
			}
		}
	}
	rgbData, err := deflateBytes(rgb)
	if err != nil {
		return Ref{}, err
	}
	dict := Dict{
		"Type":             Name("XObject"),
		"Subtype":          Name("Image"),
		"Width":            Number(w),
		"Height":           Number(h),
		"ColorSpace":       Name("DeviceRGB"),
		"BitsPerComponent": Number(8),
		"Filter":           Name("FlateDecode"),
	}
	if hasAlpha {
		alphaData, err := deflateBytes(alpha)
		if err != nil {
			return Ref{}, err
		}
		smask := b.alloc()
		b.set(smask, Stream{Dict: Dict{
			"Type":             Name("XObject"),
			"Subtype":          Name("Image"),
			"Width":            Number(w),
			"Height":           Number(h),
			"ColorSpace":       Name("DeviceGray"),
			"BitsPerComponent": Number(8),
			"Filter":           Name("FlateDecode"),
		}, Data: alphaData})
		dict["SMask"] = smask
	}
	ref := b.alloc()
	b.set(ref, Stream{Dict: dict, Data: rgbData})
	return ref, nil
}

var deflateWriterPool = sync.Pool{
	New: func() any {
		zw, err := zlib.NewWriterLevel(io.Discard, zlib.BestSpeed)
		if err != nil {
			panic(err)
		}
		return zw
	},
}

func deflateBytes(data []byte) ([]byte, error) {
	var out bytes.Buffer
	zw := deflateWriterPool.Get().(*zlib.Writer)
	zw.Reset(&out)
	defer func() {
		zw.Reset(io.Discard)
		deflateWriterPool.Put(zw)
	}()
	if _, err := zw.Write(data); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func appendPageContent(b *builder, page Dict, overlay []byte) error {
	parts, err := contentParts(b, page["Contents"], 0)
	if err != nil {
		return err
	}
	q := b.alloc()
	b.set(q, Stream{Dict: Dict{}, Data: []byte("q\n")})
	stream := b.alloc()
	b.set(stream, Stream{Dict: Dict{}, Data: overlay})
	contents := make(Array, 0, len(parts)+2)
	contents = append(contents, q)
	contents = append(contents, parts...)
	contents = append(contents, stream)
	page["Contents"] = contents
	return nil
}

func contentParts(b *builder, v Value, depth int) ([]Value, error) {
	if depth > 8 {
		return nil, fmt.Errorf("%w: page contents are nested too deeply", ErrCorrupt)
	}
	if v == nil {
		return nil, nil
	}
	switch x := v.(type) {
	case nil, Null:
		return nil, nil
	case Stream:
		ref := b.alloc()
		b.set(ref, x)
		return []Value{ref}, nil
	case Array:
		var parts []Value
		for _, item := range x {
			converted, err := contentParts(b, item, depth+1)
			if err != nil {
				return nil, err
			}
			parts = append(parts, converted...)
		}
		return parts, nil
	case Ref:
		obj, ok := b.objects[x.Num]
		if !ok {
			return nil, fmt.Errorf("%w: page contents are missing", ErrCorrupt)
		}
		if _, isStream := obj.(Stream); isStream {
			return []Value{x}, nil
		}
		return contentParts(b, obj, depth+1)
	default:
		return nil, fmt.Errorf("%w: page contents have an invalid type", ErrCorrupt)
	}
}

func writeMatrix(buf *bytes.Buffer, m [6]float64) {
	for i, value := range m {
		if i > 0 {
			buf.WriteByte(' ')
		}
		buf.WriteString(numberText(value))
	}
}

func numberText(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

// encodeWinAnsi encodes text with the WinAnsi characters Helvetica carries.
func encodeWinAnsi(text string) ([]byte, error) {
	var out []byte
	for _, r := range text {
		switch {
		case r == '\n':
			out = append(out, '\n')
		case r == '\r':
			// ignore CR
		case r == '\t':
			out = append(out, ' ')
		case r >= 0x20 && r <= 0x7e:
			out = append(out, byte(r))
		case r >= 0xa0 && r <= 0xff:
			out = append(out, byte(r))
		case r == 0x2018:
			out = append(out, 0x91)
		case r == 0x2019:
			out = append(out, 0x92)
		case r == 0x201c:
			out = append(out, 0x93)
		case r == 0x201d:
			out = append(out, 0x94)
		case r == 0x2022:
			out = append(out, 0x95)
		case r == 0x2013:
			out = append(out, 0x96)
		case r == 0x2014:
			out = append(out, 0x97)
		case r == 0x2026:
			out = append(out, 0x85)
		case r == 0x20ac:
			out = append(out, 0x80)
		default:
			return nil, fmt.Errorf("character %q can't be written with the standard PDF font", r)
		}
	}
	return out, nil
}
