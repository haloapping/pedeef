package main

import "testing"

func TestParseNumbersAndEscapedNames(t *testing.T) {
	p := newParser([]byte(`[1 2.5 -3 .25 4. +5 -0.5 1 0 R /A#20B /#2F]`))
	v, err := p.parseValue()
	if err != nil {
		t.Fatal(err)
	}
	arr, ok := v.(Array)
	if !ok {
		t.Fatalf("got %T, want an array", v)
	}
	wantNumbers := []float64{1, 2.5, -3, .25, 4, 5, -.5}
	for i, want := range wantNumbers {
		got, ok := AsNumber(arr[i])
		if !ok || got != want {
			t.Errorf("number %d = %v, want %v", i, got, want)
		}
	}
	if got, ok := arr[7].(Ref); !ok || got != (Ref{Num: 1, Gen: 0}) {
		t.Errorf("reference = %#v, want 1 0 R", arr[7])
	}
	if got, ok := arr[8].(Name); !ok || got != "A B" {
		t.Errorf("name = %#v, want A B", arr[8])
	}
	if got, ok := arr[9].(Name); !ok || got != "/" {
		t.Errorf("escaped name = %#v, want /", arr[9])
	}
}

func TestParseInvalidNumber(t *testing.T) {
	p := newParser([]byte("1.2.3"))
	if _, err := p.parseValue(); err == nil {
		t.Fatal("parser accepted an invalid number")
	}
}
