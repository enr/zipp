package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

var testEntries = []entryInfo{
	{name: "a, \"b\"\n<c>", size: 1500, kind: "file", modified: time.Date(2020, 1, 2, 3, 4, 6, 0, time.UTC)},
	{name: "dir/", kind: "dir"},
	{name: "ln", size: 4, kind: "link", target: "dir/"},
}

func TestPrintJSON(t *testing.T) {
	var out bytes.Buffer
	if err := printJSON(&out, testEntries); err != nil {
		t.Fatal(err)
	}
	var records []entryRecord
	if err := json.Unmarshal(out.Bytes(), &records); err != nil {
		t.Fatal(err)
	}
	expected := entryRecord{Name: "a, \"b\"\n<c>", Type: "file", Size: 1500, SizeHuman: "1.5 kB", Modified: "2020-01-02T03:04:06Z"}
	if len(records) != 3 || records[0] != expected || !records[1].IsDir || records[2].Target != "dir/" {
		t.Errorf("unexpected records %+v", records)
	}

	out.Reset()
	if err := printJSON(&out, nil); err != nil || out.String() != "[]\n" {
		t.Errorf("unexpected output %q without entries, error %v", out.String(), err)
	}
}

func TestPrintCSV(t *testing.T) {
	var out bytes.Buffer
	if err := printCSV(&out, testEntries); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&out).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	expected := []string{"a, \"b\"\n<c>", "file", "1500", "1.5 kB", "false", "2020-01-02T03:04:06Z", ""}
	if len(rows) != 4 || rows[0][0] != "name" || !reflect.DeepEqual(rows[1], expected) {
		t.Errorf("unexpected rows %q", rows)
	}
}

func TestPrintTableAlignsAndEscapes(t *testing.T) {
	var out bytes.Buffer
	printTable(&out, []entryInfo{{name: "\x1b[31mè", kind: "file"}, {name: "ln", kind: "link", target: "x"}}, false, false)
	expected := "NAME       TYPE\n---------------\n\\x1b[31mè  file\nln -> x    link\n"
	if out.String() != expected {
		t.Errorf("expected %q, got %q", expected, out.String())
	}
}
