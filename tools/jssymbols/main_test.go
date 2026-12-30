package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixture(t *testing.T, name, source string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTopLevelSymbolsAndPhysicalLines(t *testing.T) {
	path := fixture(t, "types.go", `package example

// Map returns a value.
// Its nested literal belongs to Map.
func Map[T any](v T) T {
    f := func() T { return v }
    return f()
}

type Pair[K, V any] struct {
    Key K
    Value V
}

// Get reads the value.
func (p *Pair[K, V]) Get() V { return p.Value }

type Box[T any] struct { item T }
func (b Box[T]) Read() T { return b.item }

//line generated.go:800
func Plain() {}
func init() { panic("must not execute") }
`)
	got, err := symbols(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []symbol{
		{3, 8, "Map"}, {10, 13, "Pair"}, {15, 16, "Pair.Get"},
		{18, 18, "Box"}, {19, 19, "Box.Read"}, {21, 22, "Plain"}, {23, 23, "init"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestGroupedDeclarationsExcludeGapsAndAmbiguousNames(t *testing.T) {
	path := fixture(t, "grouped.go", `package example

// This describes the whole group.
const (
    // First starts the sequence.
    First = iota

    Second
    _
)

var (
    A, B = 1, 2
    Callback = func() {
        var local int
        _ = local
    }
)

/* Alias documents the type. */
type Alias = string

type (
    Flag bool

    // Text has a dedicated comment.
    Text string
)
`)
	got, err := symbols(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []symbol{
		{5, 6, "First"}, {8, 8, "Second"}, {14, 17, "Callback"},
		{20, 21, "Alias"}, {24, 24, "Flag"}, {26, 27, "Text"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestJSONPathsAndEmptyResults(t *testing.T) {
	path := filepath.ToSlash(fixture(t, "tên file.go", "package example\r\nfunc Call() {}\r\n"))
	empty := fixture(t, "empty.go", "package empty\n")
	in, err := json.Marshal([]string{path, empty, path})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(map[string]any{
		path:  []map[string]any{{"start": 2, "end": 2, "name": "Call"}},
		empty: []any{},
	})
	var gotJSON, wantJSON any
	if json.Unmarshal(out.Bytes(), &gotJSON) != nil || json.Unmarshal(want, &wantJSON) != nil ||
		!reflect.DeepEqual(gotJSON, wantJSON) {
		t.Fatalf("got %s, want %s", out.Bytes(), want)
	}
	out.Reset()
	if err := run(strings.NewReader("[]"), &out); err != nil || out.String() != "{}\n" {
		t.Fatalf("empty input produced %q, %v", out.String(), err)
	}
}

func TestErrorsDoNotEmitPartialIndex(t *testing.T) {
	good := fixture(t, "ok.go", "package ok\n")
	bad := fixture(t, "syntax.go", "package bad\nfunc (\n")
	invalid, _ := json.Marshal([]string{good, bad})
	for _, input := range []string{"", "null", "[] []", "{}", `["bad.txt"]`, string(invalid)} {
		var out bytes.Buffer
		err := run(strings.NewReader(input), &out)
		if err == nil || out.Len() != 0 {
			t.Fatalf("input %q returned %v and %q", input, err, out.String())
		}
		if input == string(invalid) && !strings.Contains(err.Error(), "syntax.go") {
			t.Fatalf("parser error did not identify the file: %v", err)
		}
	}
}
