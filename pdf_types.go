package main

import (
	"fmt"
	"math"
)

// Value is a PDF object: Null, Bool, Number, Name, String, Array, Dict,
// Ref, or Stream.
type Value any

// Null is the PDF null object.
type Null struct{}

// Bool is a PDF boolean.
type Bool bool

// Number is a PDF integer or real number.
type Number float64

// Name is a PDF name without its leading slash. The bytes are decoded:
// #xx escapes in the file become their byte values.
type Name string

// String is a PDF string. Bytes holds the decoded bytes, whether the file
// wrote them as a literal or hexadecimal string.
type String struct {
	Bytes []byte
	Hex   bool
}

// Array is a PDF array.
type Array []Value

// Dict is a PDF dictionary keyed by decoded names.
type Dict map[string]Value

// Ref is an indirect reference: Num Gen R.
type Ref struct {
	Num int
	Gen int
}

// Stream is a PDF stream. Data is still encoded by the filters in Dict.
type Stream struct {
	Dict Dict
	Data []byte
}

// CloneDict returns a shallow copy of d.
func CloneDict(d Dict) Dict {
	if d == nil {
		return nil
	}
	out := make(Dict, len(d))
	for k, v := range d {
		out[k] = v
	}
	return out
}

// Int returns the value of an integer Number.
func Int(v Value) (int, bool) {
	n, ok := v.(Number)
	if !ok || math.IsNaN(float64(n)) || math.IsInf(float64(n), 0) {
		return 0, false
	}
	f := float64(n)
	if f != math.Trunc(f) || f < -1<<31 || f > 1<<31-1 {
		return 0, false
	}
	return int(f), true
}

// AsNumber returns a Number as a float64.
func AsNumber(v Value) (float64, bool) {
	n, ok := v.(Number)
	return float64(n), ok
}

// AsDict returns the dictionary a value holds, looking through references.
func (d *Document) AsDict(v Value) (Dict, error) {
	v, err := d.Resolve(v)
	if err != nil {
		return nil, err
	}
	dict, ok := v.(Dict)
	if !ok {
		return nil, fmt.Errorf("%w: expected a dictionary, found %s", ErrCorrupt, kindOf(v))
	}
	return dict, nil
}

// AsArray returns the array a value holds, looking through references.
func (d *Document) AsArray(v Value) (Array, error) {
	v, err := d.Resolve(v)
	if err != nil {
		return nil, err
	}
	array, ok := v.(Array)
	if !ok {
		return nil, fmt.Errorf("%w: expected an array, found %s", ErrCorrupt, kindOf(v))
	}
	return array, nil
}

// AsInt returns the integer a value holds, looking through references.
func (d *Document) AsInt(v Value) (int, error) {
	v, err := d.Resolve(v)
	if err != nil {
		return 0, err
	}
	n, ok := Int(v)
	if !ok {
		return 0, fmt.Errorf("%w: expected an integer, found %s", ErrCorrupt, kindOf(v))
	}
	return n, nil
}

func kindOf(v Value) string {
	switch v.(type) {
	case nil, Null:
		return "null"
	case Bool:
		return "a boolean"
	case Number:
		return "a number"
	case Name:
		return "a name"
	case String:
		return "a string"
	case Array:
		return "an array"
	case Dict:
		return "a dictionary"
	case Ref:
		return "a reference"
	case Stream:
		return "a stream"
	default:
		return fmt.Sprintf("%T", v)
	}
}
