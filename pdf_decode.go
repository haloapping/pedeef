package main

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"fmt"
	"io"
)

// maxDecodedStream caps decompression of cross-reference and object streams.
// Encoded page content is copied as-is and is not subject to this limit.
const maxDecodedStream = 256 << 20

// decodeStream applies the stream's filters. It is used for cross-reference
// and object streams only; page streams stay encoded and are copied verbatim.
func (d *Document) decodeStream(stream Stream) ([]byte, error) {
	filters, err := filterList(d, stream.Dict["Filter"])
	if err != nil {
		return nil, err
	}
	params, err := filterParams(d, stream.Dict["DecodeParms"], len(filters))
	if err != nil {
		return nil, err
	}
	data := stream.Data
	for i, filter := range filters {
		switch filter {
		case "FlateDecode", "Fl":
			data, err = flateDecode(data)
			if err == nil {
				data, err = applyPredictor(data, params[i])
			}
		case "ASCIIHexDecode", "AHx":
			data, err = asciiHexDecode(data)
		case "ASCII85Decode", "A85":
			data, err = ascii85Decode(data)
		case "RunLengthDecode", "RL":
			data, err = runLengthDecode(data)
		case "LZWDecode", "LZW":
			early := true
			if params[i] != nil && params[i]["EarlyChange"] != nil {
				if n, ok := Int(params[i]["EarlyChange"]); ok {
					early = n != 0
				}
			}
			data, err = lzwDecode(data, early)
			if err == nil {
				data, err = applyPredictor(data, params[i])
			}
		default:
			return nil, fmt.Errorf("%w: stream filter %s", ErrUnsupported, filter)
		}
		if err != nil {
			return nil, err
		}
		if len(data) > maxDecodedStream {
			return nil, fmt.Errorf("%w: decoded stream is larger than %d bytes", ErrUnsupported, maxDecodedStream)
		}
	}
	return data, nil
}

func filterList(d *Document, v Value) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	if d != nil {
		resolved, err := d.Resolve(v)
		if err != nil {
			return nil, err
		}
		v = resolved
	}
	switch x := v.(type) {
	case Name:
		return []string{string(x)}, nil
	case Array:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if d != nil {
				resolved, err := d.Resolve(item)
				if err != nil {
					return nil, err
				}
				item = resolved
			}
			name, ok := item.(Name)
			if !ok {
				return nil, fmt.Errorf("%w: stream filter is not a name", ErrCorrupt)
			}
			out = append(out, string(name))
		}
		return out, nil
	case Null, nil:
		return nil, nil
	default:
		return nil, fmt.Errorf("%w: invalid stream filter", ErrCorrupt)
	}
}

func filterParams(d *Document, v Value, n int) ([]Dict, error) {
	out := make([]Dict, n)
	if v == nil || n == 0 {
		return out, nil
	}
	if d != nil {
		resolved, err := d.Resolve(v)
		if err != nil {
			return nil, err
		}
		v = resolved
	}
	switch x := v.(type) {
	case Dict:
		for i := range out {
			out[i] = x
		}
	case Array:
		for i := 0; i < n && i < len(x); i++ {
			p := x[i]
			if d != nil {
				resolved, err := d.Resolve(p)
				if err != nil {
					return nil, err
				}
				p = resolved
			}
			switch y := p.(type) {
			case nil, Null:
			case Dict:
				out[i] = y
			default:
				return nil, fmt.Errorf("%w: invalid decode parameters", ErrCorrupt)
			}
		}
	case Null:
	default:
		return nil, fmt.Errorf("%w: invalid decode parameters", ErrCorrupt)
	}
	return out, nil
}

func flateDecode(data []byte) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err == nil {
		out, err := readLimited(zr)
		if err == nil {
			return out, nil
		}
	}
	// Some PDFs omit zlib's two-byte header. Flate accepts the raw stream.
	fr := flate.NewReader(bytes.NewReader(data))
	return readLimited(fr)
}

func readLimited(r io.Reader) ([]byte, error) {
	if closer, ok := r.(io.Closer); ok {
		defer closer.Close()
	}
	out, err := io.ReadAll(io.LimitReader(r, maxDecodedStream+1))
	if err != nil {
		return nil, fmt.Errorf("%w: cannot decompress stream: %v", ErrCorrupt, err)
	}
	if len(out) > maxDecodedStream {
		return nil, fmt.Errorf("%w: decompressed stream is larger than %d bytes", ErrUnsupported, maxDecodedStream)
	}
	return out, nil
}

func asciiHexDecode(data []byte) ([]byte, error) {
	var digits []byte
	for _, c := range data {
		if c == '>' {
			break
		}
		if whiteSpace[c] {
			continue
		}
		if _, ok := fromHex(c); !ok {
			return nil, fmt.Errorf("%w: invalid ASCIIHex data", ErrCorrupt)
		}
		digits = append(digits, c)
	}
	if len(digits)%2 == 1 {
		digits = append(digits, '0')
	}
	out := make([]byte, len(digits)/2)
	for i := range out {
		h1, _ := fromHex(digits[2*i])
		h2, _ := fromHex(digits[2*i+1])
		out[i] = h1<<4 | h2
	}
	return out, nil
}

func ascii85Decode(data []byte) ([]byte, error) {
	if i := bytes.Index(data, []byte("~>")); i >= 0 {
		data = data[:i]
	}
	data = bytes.TrimSpace(data)
	if bytes.HasPrefix(data, []byte("<~")) {
		data = data[2:]
	}
	var out []byte
	var group [5]byte
	n := 0
	flush := func(count int) {
		var value uint32
		for i := 0; i < 5; i++ {
			c := byte('u')
			if i < count {
				c = group[i]
			}
			value = value*85 + uint32(c-'!')
		}
		out = append(out, byte(value>>24), byte(value>>16), byte(value>>8), byte(value))
	}
	for _, c := range data {
		switch {
		case whiteSpace[c]:
			continue
		case c == 'z' && n == 0:
			out = append(out, 0, 0, 0, 0)
		case c < '!' || c > 'u':
			return nil, fmt.Errorf("%w: invalid ASCII85 data", ErrCorrupt)
		default:
			group[n] = c
			n++
			if n == 5 {
				flush(5)
				n = 0
			}
		}
		if len(out) > maxDecodedStream {
			return nil, fmt.Errorf("%w: decoded stream is too large", ErrUnsupported)
		}
	}
	if n > 0 {
		if n == 1 {
			return nil, fmt.Errorf("%w: truncated ASCII85 data", ErrCorrupt)
		}
		before := len(out)
		flush(n)
		out = out[:before+n-1]
	}
	return out, nil
}

func runLengthDecode(data []byte) ([]byte, error) {
	var out []byte
	for i := 0; i < len(data); {
		n := int(data[i])
		i++
		switch {
		case n == 128:
			return out, nil
		case n < 128:
			count := n + 1
			if i+count > len(data) {
				return nil, fmt.Errorf("%w: truncated RunLength data", ErrCorrupt)
			}
			out = append(out, data[i:i+count]...)
			i += count
		default:
			if i >= len(data) {
				return nil, fmt.Errorf("%w: truncated RunLength data", ErrCorrupt)
			}
			count := 257 - n
			if len(out)+count > maxDecodedStream {
				return nil, fmt.Errorf("%w: decoded stream is too large", ErrUnsupported)
			}
			out = append(out, bytes.Repeat(data[i:i+1], count)...)
			i++
		}
	}
	return out, nil
}

// lzwDecode implements PDF's LZW with MSB-first codes and the early-change
// rule. compress/lzw cannot be used here: PDF starts with 9-bit codes and
// raises the width one code earlier than GIF's decoder.
func lzwDecode(data []byte, early bool) ([]byte, error) {
	const clear = 256
	const eod = 257
	var out []byte
	table := make([][]byte, 4096)
	reset := func() {
		for i := range table {
			table[i] = nil
		}
		for i := 0; i < 256; i++ {
			table[i] = []byte{byte(i)}
		}
	}
	reset()
	width := 9
	next := 258
	var prev []byte
	bitPos := 0
	readCode := func() (int, bool) {
		if bitPos+width > len(data)*8 {
			return 0, false
		}
		code := 0
		for i := 0; i < width; i++ {
			bit := (data[bitPos/8] >> (7 - bitPos%8)) & 1
			code = code<<1 | int(bit)
			bitPos++
		}
		return code, true
	}
	for {
		code, ok := readCode()
		if !ok {
			break
		}
		switch {
		case code == clear:
			reset()
			width = 9
			next = 258
			prev = nil
			continue
		case code == eod:
			return out, nil
		}
		var entry []byte
		if code < next && table[code] != nil {
			entry = table[code]
		} else if code == next && prev != nil {
			entry = append(append([]byte{}, prev...), prev[0])
		} else {
			return nil, fmt.Errorf("%w: invalid LZW code", ErrCorrupt)
		}
		out = append(out, entry...)
		if len(out) > maxDecodedStream {
			return nil, fmt.Errorf("%w: decoded stream is too large", ErrUnsupported)
		}
		if prev != nil && next < len(table) {
			table[next] = append(append([]byte{}, prev...), entry[0])
			next++
			change := next + 1
			if early {
				change = next
			}
			switch {
			case change >= 2048:
				width = 12
			case change >= 1024:
				width = 11
			case change >= 512:
				width = 10
			}
		}
		prev = entry
	}
	return out, nil
}

func applyPredictor(data []byte, params Dict) ([]byte, error) {
	if params == nil {
		return data, nil
	}
	predictor := 1
	if n, ok := Int(params["Predictor"]); ok {
		predictor = n
	}
	if predictor <= 1 {
		return data, nil
	}
	columns := 1
	if n, ok := Int(params["Columns"]); ok {
		columns = n
	}
	colors := 1
	if n, ok := Int(params["Colors"]); ok {
		colors = n
	}
	bits := 8
	if n, ok := Int(params["BitsPerComponent"]); ok {
		bits = n
	}
	if columns <= 0 || colors <= 0 || (bits != 1 && bits != 2 && bits != 4 && bits != 8 && bits != 16) {
		return nil, fmt.Errorf("%w: invalid predictor parameters", ErrCorrupt)
	}
	rowBytes := (columns*colors*bits + 7) / 8
	if rowBytes <= 0 || rowBytes > maxDecodedStream {
		return nil, fmt.Errorf("%w: invalid predictor row size", ErrCorrupt)
	}
	bpp := (colors*bits + 7) / 8
	if bpp < 1 {
		bpp = 1
	}
	switch {
	case predictor == 2:
		if bits != 8 {
			return nil, fmt.Errorf("%w: TIFF predictor with %d bits", ErrUnsupported, bits)
		}
		out := append([]byte{}, data...)
		for row := 0; row+rowBytes <= len(out); row += rowBytes {
			for i := bpp; i < rowBytes; i++ {
				out[row+i] += out[row+i-bpp]
			}
		}
		return out, nil
	case predictor >= 10:
		var out []byte
		var prev []byte
		for pos := 0; pos < len(data); {
			if pos+1+rowBytes > len(data) {
				return nil, fmt.Errorf("%w: truncated PNG predictor row", ErrCorrupt)
			}
			kind := data[pos]
			row := append([]byte{}, data[pos+1:pos+1+rowBytes]...)
			for i := 0; i < rowBytes; i++ {
				var left, up, upLeft byte
				if i >= bpp {
					left = row[i-bpp]
				}
				if prev != nil {
					up = prev[i]
					if i >= bpp {
						upLeft = prev[i-bpp]
					}
				}
				switch kind {
				case 0:
				case 1:
					row[i] += left
				case 2:
					row[i] += up
				case 3:
					row[i] += byte((int(left) + int(up)) / 2)
				case 4:
					row[i] += paeth(left, up, upLeft)
				default:
					return nil, fmt.Errorf("%w: invalid PNG predictor filter %d", ErrCorrupt, kind)
				}
			}
			out = append(out, row...)
			prev = row
			pos += 1 + rowBytes
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%w: predictor %d", ErrUnsupported, predictor)
	}
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa := absInt(p - int(a))
	pb := absInt(p - int(b))
	pc := absInt(p - int(c))
	switch {
	case pa <= pb && pa <= pc:
		return a
	case pb <= pc:
		return b
	default:
		return c
	}
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
