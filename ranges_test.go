package main

import (
	"reflect"
	"testing"
)

func TestParseRanges(t *testing.T) {
	tests := []struct {
		input string
		pages int
		want  []PageRange
	}{
		{"1-3, 5, 8-10", 10, []PageRange{{From: 1, To: 3}, {From: 5, To: 5}, {From: 8, To: 10}}},
		{"7", 7, []PageRange{{From: 7, To: 7}}},
		{"1 - 2, 4", 5, []PageRange{{From: 1, To: 2}, {From: 4, To: 4}}},
		{"5, 1–2", 5, []PageRange{{From: 5, To: 5}, {From: 1, To: 2}}},
		{" 3 , 1-2 ", 3, []PageRange{{From: 3, To: 3}, {From: 1, To: 2}}},
	}
	for _, tc := range tests {
		got, err := parseRanges(tc.input, tc.pages)
		if err != nil {
			t.Errorf("parseRanges(%q): %v", tc.input, err)
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseRanges(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestParseRangesErrors(t *testing.T) {
	tests := []struct {
		input string
		pages int
		part  string
	}{
		{"", 5, "enter page ranges"},
		{"   ", 5, "enter page ranges"},
		{"0-2", 5, "start at 1"},
		{"3-1", 5, "ends before"},
		{"1-6", 5, "has 5 pages"},
		{"1,,2", 5, "page number"},
		{"1-", 5, "after it"},
		{"1 2", 5, "commas"},
		{"1-3,3-4", 5, "overlap"},
		{"1,1", 5, "overlap"},
	}
	for _, tc := range tests {
		_, err := parseRanges(tc.input, tc.pages)
		if err == nil {
			t.Errorf("parseRanges(%q) succeeded, want an error", tc.input)
			continue
		}
		if !contains(err.Error(), tc.part) {
			t.Errorf("parseRanges(%q) error = %q, want it to mention %q", tc.input, err, tc.part)
		}
	}
}

func contains(s, part string) bool {
	for i := 0; i+len(part) <= len(s); i++ {
		if s[i:i+len(part)] == part {
			return true
		}
	}
	return false
}

func TestFormatBytes(t *testing.T) {
	tests := map[int64]string{
		0:         "0 B",
		999:       "999 B",
		1024:      "1.0 KB",
		1536:      "1.5 KB",
		10 * 1024: "10.0 KB",
		2 << 20:   "2.0 MB",
		100 << 20: "100 MB",
	}
	for n, want := range tests {
		if got := formatBytes(n); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
