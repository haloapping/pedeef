package main

import (
	"bytes"
	"compress/lzw"
	"testing"
)

func TestASCII85Decode(t *testing.T) {
	// Vectors from Python's base64.a85encode.
	tests := []struct {
		encoded string
		want    string
	}{
		{"<~BOu!rD]j7BEbo7~>", "hello world"},
		{"BOu!rD]j7BEbo7", "hello world"},
		{"<~:h=0KAS*&]6q.~>", "Pedeef PDF"},
	}
	for _, tc := range tests {
		got, err := ascii85Decode([]byte(tc.encoded))
		if err != nil {
			t.Errorf("ascii85Decode(%q): %v", tc.encoded, err)
			continue
		}
		if string(got) != tc.want {
			t.Errorf("ascii85Decode(%q) = %q, want %q", tc.encoded, got, tc.want)
		}
	}
}

func TestHexAndRunLengthDecode(t *testing.T) {
	hex, err := asciiHexDecode([]byte("48 65 6c 6c 6f>"))
	if err != nil || string(hex) != "Hello" {
		t.Errorf("ASCIIHex = %q, %v", hex, err)
	}
	// 2 literal bytes ("Hi"), then three "!" (257-254 = 3), then EOD.
	run, err := runLengthDecode([]byte{1, 'H', 'i', 254, '!', 128})
	if err != nil || string(run) != "Hi!!!" {
		t.Errorf("RunLength = %q, %v", run, err)
	}
}

func TestLZWDecodeMatchesGoEncoder(t *testing.T) {
	want := []byte("Pedeef merges and splits PDFs. Pedeef merges and splits PDFs.")
	var encoded bytes.Buffer
	writer := lzw.NewWriter(&encoded, lzw.MSB, 8)
	if _, err := writer.Write(want); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := lzwDecode(encoded.Bytes(), true)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("LZW decoded %q, want %q", got, want)
	}
}

func TestPNGPredictor(t *testing.T) {
	// Two rows of four bytes, each beginning with filter 2 (Up).
	// Row 1: 10 20 30 40, then Up over the zero row.
	// Row 2: 1 2 3 4, added to the previous row.
	rows := []byte{2, 10, 20, 30, 40, 2, 1, 2, 3, 4}
	got, err := applyPredictor(rows, Dict{
		"Predictor":        Number(12),
		"Columns":          Number(4),
		"Colors":           Number(1),
		"BitsPerComponent": Number(8),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{10, 20, 30, 40, 11, 22, 33, 44}
	if !bytes.Equal(got, want) {
		t.Errorf("predictor = %v, want %v", got, want)
	}
}
