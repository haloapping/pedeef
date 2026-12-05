package main

import (
	"bytes"
	"fmt"
)

const (
	maxParseDepth = 256
	maxContainers = 5_000_000
)

var (
	whiteSpace = [256]bool{' ': true, '\t': true, '\n': true, '\f': true, '\r': true, 0: true}
	delimiter  = [256]bool{'(': true, ')': true, '<': true, '>': true, '[': true, ']': true, '{': true, '}': true, '/': true, '%': true}
)

// commonNameValues are shared by every document. Most PDF names repeat in
// every dictionary; returning pre-boxed values avoids a string allocation and
// an interface allocation for each occurrence.
var commonNameValues = map[string]Value{
	"Annots":           Name("Annots"),
	"BaseFont":         Name("BaseFont"),
	"BBox":             Name("BBox"),
	"BitsPerComponent": Name("BitsPerComponent"),
	"Catalog":          Name("Catalog"),
	"ColorSpace":       Name("ColorSpace"),
	"Contents":         Name("Contents"),
	"Count":            Name("Count"),
	"CropBox":          Name("CropBox"),
	"DecodeParms":      Name("DecodeParms"),
	"DeviceGray":       Name("DeviceGray"),
	"DeviceRGB":        Name("DeviceRGB"),
	"Encoding":         Name("Encoding"),
	"Filter":           Name("Filter"),
	"FlateDecode":      Name("FlateDecode"),
	"Font":             Name("Font"),
	"FontDescriptor":   Name("FontDescriptor"),
	"Form":             Name("Form"),
	"Group":            Name("Group"),
	"Height":           Name("Height"),
	"Image":            Name("Image"),
	"Length":           Name("Length"),
	"MediaBox":         Name("MediaBox"),
	"ObjStm":           Name("ObjStm"),
	"Page":             Name("Page"),
	"Pages":            Name("Pages"),
	"Parent":           Name("Parent"),
	"Predictor":        Name("Predictor"),
	"ProcSet":          Name("ProcSet"),
	"Resources":        Name("Resources"),
	"Rotate":           Name("Rotate"),
	"SMask":            Name("SMask"),
	"Subtype":          Name("Subtype"),
	"Type":             Name("Type"),
	"Width":            Name("Width"),
	"Widths":           Name("Widths"),
	"XObject":          Name("XObject"),
}

type parser struct {
	data  []byte
	pos   int
	depth int
	items int
	names map[string]Value
}

func newParser(data []byte) *parser {
	return &parser{data: data}
}

func newParserWithNames(data []byte, names map[string]Value) *parser {
	return &parser{data: data, names: names}
}

func (p *parser) internName(raw []byte) Value {
	if value, ok := commonNameValues[string(raw)]; ok {
		return value
	}
	if p.names == nil {
		return Name(raw)
	}
	if value, ok := p.names[string(raw)]; ok {
		return value
	}
	name := string(raw)
	value := Name(name)
	p.names[name] = value
	return value
}

func (p *parser) errf(format string, args ...any) error {
	return fmt.Errorf("%w at byte %d: %s", ErrCorrupt, p.pos, fmt.Sprintf(format, args...))
}

func (p *parser) skipSpace() {
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		switch {
		case whiteSpace[c]:
			p.pos++
		case c == '%':
			for p.pos < len(p.data) && p.data[p.pos] != '\n' && p.data[p.pos] != '\r' {
				p.pos++
			}
		default:
			return
		}
	}
}

func (p *parser) peek(prefix string) bool {
	return bytes.HasPrefix(p.data[p.pos:], []byte(prefix))
}

// keyword consumes prefix if it is followed by a delimiter or whitespace, so
// that "R" does not match the start of "Root".
func (p *parser) keyword(prefix string) bool {
	if !p.peek(prefix) {
		return false
	}
	end := p.pos + len(prefix)
	if end < len(p.data) {
		c := p.data[end]
		if !whiteSpace[c] && !delimiter[c] {
			return false
		}
	}
	p.pos = end
	return true
}

func (p *parser) integer() (int, bool) {
	p.skipSpace()
	start := p.pos
	neg := false
	if p.pos < len(p.data) && (p.data[p.pos] == '+' || p.data[p.pos] == '-') {
		neg = p.data[p.pos] == '-'
		p.pos++
	}
	digits := p.pos
	n := 0
	const maxInt = int(^uint(0) >> 1)
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		if c < '0' || c > '9' {
			break
		}
		digit := int(c - '0')
		if n > (maxInt-digit)/10 {
			p.pos = start
			return 0, false
		}
		n = n*10 + digit
		p.pos++
	}
	if p.pos == digits {
		p.pos = start
		return 0, false
	}
	if neg {
		n = -n
	}
	return n, true
}

func (p *parser) parseValue() (Value, error) {
	p.skipSpace()
	if p.pos >= len(p.data) {
		return nil, p.errf("unexpected end of file")
	}
	switch c := p.data[p.pos]; {
	case c == '/':
		return p.parseName()
	case c == '(':
		return p.parseLiteralString()
	case c == '<':
		if p.peek("<<") {
			return p.parseDict()
		}
		return p.parseHexString()
	case c == '[':
		return p.parseArray()
	case c == ']' || c == '>' || c == ')' || c == '}' || c == '{':
		return nil, p.errf("unexpected %q", c)
	case isNumberStart(c):
		return p.parseNumberOrRef()
	default:
		start := p.pos
		for p.pos < len(p.data) {
			ch := p.data[p.pos]
			if whiteSpace[ch] || delimiter[ch] {
				break
			}
			p.pos++
		}
		tok := p.data[start:p.pos]
		switch {
		case bytes.Equal(tok, []byte("true")):
			return Bool(true), nil
		case bytes.Equal(tok, []byte("false")):
			return Bool(false), nil
		case bytes.Equal(tok, []byte("null")):
			return Null{}, nil
		case len(tok) == 0:
			return nil, p.errf("unexpected %q", c)
		default:
			return nil, p.errf("unexpected token %q", tok)
		}
	}
}

func isNumberStart(c byte) bool {
	return (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'
}

func (p *parser) parseNumberOrRef() (Value, error) {
	start := p.pos
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		if whiteSpace[c] || delimiter[c] {
			break
		}
		p.pos++
	}
	tok := p.data[start:p.pos]
	if len(tok) == 0 {
		return nil, p.errf("expected a number")
	}
	// A reference is three integer tokens ending in R. Parse integers
	// directly from the source bytes; most PDF numbers are integers, so no
	// token string or float conversion is needed on the common path.
	if n, ok := parseIntToken(tok); ok {
		save := p.pos
		p.skipSpace()
		gen, genOK := p.integer()
		if genOK {
			p.skipSpace()
			if p.keyword("R") {
				if n < 0 || gen < 0 {
					return nil, p.errf("negative reference %d %d R", n, gen)
				}
				if n > 100_000_000 || gen > 65_535 {
					return nil, p.errf("reference out of range %d %d R", n, gen)
				}
				return boxedRef(n, gen), nil
			}
		}
		p.pos = save
		return boxedNumber(n), nil
	}
	f, ok := parseRealToken(tok)
	if !ok {
		return nil, p.errf("invalid number %q", tok)
	}
	return Number(f), nil
}

func parseIntToken(tok []byte) (int, bool) {
	if len(tok) == 0 {
		return 0, false
	}
	i := 0
	neg := false
	if tok[0] == '+' || tok[0] == '-' {
		neg = tok[0] == '-'
		i++
	}
	if i == len(tok) {
		return 0, false
	}
	const maxInt = int(^uint(0) >> 1)
	n := 0
	for ; i < len(tok); i++ {
		c := tok[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		digit := int(c - '0')
		if n > (maxInt-digit)/10 {
			return 0, false
		}
		n = n*10 + digit
	}
	if neg {
		n = -n
	}
	return n, true
}

func parseRealToken(tok []byte) (float64, bool) {
	i := 0
	neg := false
	if i < len(tok) && (tok[i] == '+' || tok[i] == '-') {
		neg = tok[i] == '-'
		i++
	}
	var whole, fraction, scale float64
	scale = 1
	sawDigit := false
	sawDot := false
	for ; i < len(tok); i++ {
		c := tok[i]
		switch {
		case c >= '0' && c <= '9':
			sawDigit = true
			digit := float64(c - '0')
			if sawDot {
				fraction = fraction*10 + digit
				scale *= 10
			} else {
				whole = whole*10 + digit
			}
		case c == '.' && !sawDot:
			sawDot = true
		default:
			return 0, false
		}
	}
	if !sawDigit {
		return 0, false
	}
	f := whole + fraction/scale
	if neg {
		f = -f
	}
	return f, true
}

func (p *parser) parseName() (Value, error) {
	p.pos++ // '/'
	start := p.pos
	// Most names have no # escapes. Build a stack buffer only for the
	// escaped ones, then allocate exactly one string for the result.
	var buf [64]byte
	out := buf[:0]
	escaped := false
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		if whiteSpace[c] || delimiter[c] {
			break
		}
		if c == '#' && p.pos+2 < len(p.data) {
			h1, ok1 := fromHex(p.data[p.pos+1])
			h2, ok2 := fromHex(p.data[p.pos+2])
			if ok1 && ok2 {
				if !escaped {
					out = append(out, p.data[start:p.pos]...)
					escaped = true
				}
				out = append(out, h1<<4|h2)
				p.pos += 3
				continue
			}
		}
		if escaped {
			out = append(out, c)
		}
		p.pos++
	}
	if !escaped {
		return p.internName(p.data[start:p.pos]), nil
	}
	return p.internName(out), nil
}

func (p *parser) parseLiteralString() (Value, error) {
	p.pos++ // '('
	var out []byte
	depth := 1
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		switch c {
		case '\\':
			p.pos++
			if p.pos >= len(p.data) {
				return nil, p.errf("unterminated string escape")
			}
			e := p.data[p.pos]
			switch e {
			case 'n':
				out = append(out, '\n')
				p.pos++
			case 'r':
				out = append(out, '\r')
				p.pos++
			case 't':
				out = append(out, '\t')
				p.pos++
			case 'b':
				out = append(out, '\b')
				p.pos++
			case 'f':
				out = append(out, '\f')
				p.pos++
			case '(', ')', '\\':
				out = append(out, e)
				p.pos++
			case '\r':
				p.pos++
				if p.pos < len(p.data) && p.data[p.pos] == '\n' {
					p.pos++
				}
			case '\n':
				p.pos++
			default:
				if e >= '0' && e <= '7' {
					v := 0
					for i := 0; i < 3 && p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '7'; i++ {
						v = v*8 + int(p.data[p.pos]-'0')
						p.pos++
					}
					out = append(out, byte(v))
				} else {
					out = append(out, e)
					p.pos++
				}
			}
		case '(':
			depth++
			out = append(out, c)
			p.pos++
		case ')':
			depth--
			p.pos++
			if depth == 0 {
				return String{Bytes: out}, nil
			}
			out = append(out, c)
		case '\r':
			out = append(out, '\n')
			p.pos++
			if p.pos < len(p.data) && p.data[p.pos] == '\n' {
				p.pos++
			}
		case '\n':
			out = append(out, '\n')
			p.pos++
		default:
			out = append(out, c)
			p.pos++
		}
	}
	return nil, p.errf("unterminated string")
}

func (p *parser) parseHexString() (Value, error) {
	p.pos++ // '<'
	var digits []byte
	for p.pos < len(p.data) && p.data[p.pos] != '>' {
		c := p.data[p.pos]
		if !whiteSpace[c] {
			if _, ok := fromHex(c); !ok {
				return nil, p.errf("invalid hexadecimal string")
			}
			digits = append(digits, c)
		}
		p.pos++
	}
	if p.pos >= len(p.data) {
		return nil, p.errf("unterminated hexadecimal string")
	}
	p.pos++ // '>'
	if len(digits)%2 == 1 {
		digits = append(digits, '0')
	}
	out := make([]byte, len(digits)/2)
	for i := range out {
		h1, _ := fromHex(digits[i*2])
		h2, _ := fromHex(digits[i*2+1])
		out[i] = h1<<4 | h2
	}
	return String{Bytes: out, Hex: true}, nil
}

func fromHex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

func (p *parser) parseArray() (Value, error) {
	if p.depth >= maxParseDepth {
		return nil, p.errf("arrays nested too deeply")
	}
	p.depth++
	defer func() { p.depth-- }()
	p.pos++ // '['
	arr := Array{}
	for {
		p.skipSpace()
		if p.pos >= len(p.data) {
			return nil, p.errf("unterminated array")
		}
		if p.data[p.pos] == ']' {
			p.pos++
			return arr, nil
		}
		v, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		arr = append(arr, v)
		p.items++
		if p.items > maxContainers {
			return nil, p.errf("too many objects")
		}
	}
}

func (p *parser) parseDict() (Value, error) {
	if p.depth >= maxParseDepth {
		return nil, p.errf("dictionaries nested too deeply")
	}
	p.depth++
	defer func() { p.depth-- }()
	p.pos += 2 // '<<'
	dict := Dict{}
	for {
		p.skipSpace()
		if p.pos >= len(p.data) {
			return nil, p.errf("unterminated dictionary")
		}
		if p.peek(">>") {
			p.pos += 2
			return dict, nil
		}
		if p.data[p.pos] != '/' {
			return nil, p.errf("expected a dictionary key")
		}
		key, err := p.parseName()
		if err != nil {
			return nil, err
		}
		value, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		dict[string(key.(Name))] = value
		p.items++
		if p.items > maxContainers {
			return nil, p.errf("too many objects")
		}
	}
}

// parseIndirect parses the object whose "n g obj" starts at offset. The
// resolveLength callback lets a stream read an indirect /Length that the
// document's cross-reference table already knows.
func parseIndirect(data []byte, offset int, resolveLength func(Ref) (int, bool), names map[string]Value) (Value, error) {
	if offset < 0 || offset >= len(data) {
		return nil, fmt.Errorf("%w: object offset %d is outside the file", ErrCorrupt, offset)
	}
	p := newParserWithNames(data, names)
	p.pos = offset
	p.skipSpace()
	if _, ok := p.integer(); !ok {
		return nil, p.errf("expected an object number")
	}
	if _, ok := p.integer(); !ok {
		return nil, p.errf("expected an object generation")
	}
	p.skipSpace()
	if !p.keyword("obj") {
		return nil, p.errf("expected obj")
	}
	v, err := p.parseValue()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if dict, ok := v.(Dict); ok && p.keyword("stream") {
		return p.readStream(dict, resolveLength)
	}
	return v, nil
}

func (p *parser) readStream(dict Dict, resolveLength func(Ref) (int, bool)) (Value, error) {
	// The stream keyword is followed by CRLF or LF (and occasionally bare
	// CR in the wild).
	switch {
	case p.pos+1 < len(p.data) && p.data[p.pos] == '\r' && p.data[p.pos+1] == '\n':
		p.pos += 2
	case p.pos < len(p.data) && p.data[p.pos] == '\n':
		p.pos++
	case p.pos < len(p.data) && p.data[p.pos] == '\r':
		p.pos++
	default:
		return nil, p.errf("stream keyword without an end of line")
	}
	start := p.pos
	length := -1
	switch n := dict["Length"].(type) {
	case Number:
		if i, ok := Int(n); ok {
			length = i
		}
	case Ref:
		if resolveLength != nil {
			if i, ok := resolveLength(n); ok {
				length = i
			}
		}
	}
	if length < 0 || start+length > len(p.data) {
		// A bad or indirect /Length must not make the document unreadable.
		// Scan for endstream and trim the end-of-line that belongs to it.
		idx := bytes.Index(p.data[start:], []byte("endstream"))
		if idx < 0 {
			return nil, p.errf("stream has no endstream")
		}
		end := start + idx
		if end > start && p.data[end-1] == '\n' {
			end--
			if end > start && p.data[end-1] == '\r' {
				end--
			}
		} else if end > start && p.data[end-1] == '\r' {
			end--
		}
		p.pos = start + idx + len("endstream")
		return Stream{Dict: dict, Data: p.data[start:end]}, nil
	}
	p.pos = start + length
	// Accept the endstream marker after the declared bytes. Some writers put
	// extra line endings before it.
	save := p.pos
	p.skipSpace()
	if !p.keyword("endstream") {
		p.pos = save
	}
	return Stream{Dict: dict, Data: p.data[start : start+length]}, nil
}
