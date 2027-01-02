package core

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/enr/go-files/files"
	"github.com/enr/zipp/lib/zipext"
)

func TestRun(t *testing.T) {
	salt := Timestamp()
	readme, _ := filepath.Abs(`../../README.md`)
	testBaseDir, _ := filepath.Abs(`../../test`)
	origFile := filepath.Join(testBaseDir, `data`, `corporate.ear`)
	testFile := filepath.Join(testBaseDir, `work`, fmt.Sprintf(`corporate-%s.ear`, salt))

	ex := files.Exists(testFile)
	if ex {
		err := os.Remove(testFile)
		if err != nil {
			t.Error(err)
		}
	}
	err := copyFile(origFile, testFile, t)
	if err != nil {
		t.Error(err)
	}
	ui := NewUI(VerbosityVerbose)
	sut := NewZipWriter(ui)

	innerPathLastToken := fmt.Sprintf(`com/example/readme-%s.md`, salt)
	request := WriterRequest{
		FileToAdd: readme,
		InnerPath: fmt.Sprintf(`webapp.war#WEB-INF/lib/library.jar#%s`, innerPathLastToken),
		ZipPath:   testFile,
	}

	err = sut.Write(request)
	if err != nil {
		t.Error(err)
	}

	tmp, err := extractToTmp(t, testFile)
	if err != nil {
		t.Error(err)
	}

	wf := path.Join(tmp, `webapp.war`)

	tmp, err = extractToTmp(t, wf)
	if err != nil {
		t.Error(err)
	}

	lf := path.Join(tmp, `WEB-INF/lib/library.jar`)

	tmp, err = extractToTmp(t, lf)
	if err != nil {
		t.Error(err)
	}

	actual := path.Join(tmp, innerPathLastToken)
	if !files.Exists(actual) {
		t.Errorf(`No written file %s`, innerPathLastToken)
	}
}

func extractToTmp(t *testing.T, zipPath string) (string, error) {
	dir := t.TempDir()
	return dir, zipext.Extract(zipPath, dir)
}

func copyFile(src string, dest string, t *testing.T) error {
	from, err := os.Open(src)
	if err != nil {
		return err
	}
	defer from.Close()

	to, err := os.OpenFile(dest, os.O_RDWR|os.O_CREATE, 0666)
	if err != nil {
		return err
	}
	defer to.Close()

	_, err = io.Copy(to, from)
	if err != nil {
		return err
	}
	return nil
}

func TestWriteArchiveWithSymlinks(t *testing.T) {
	tmp := t.TempDir()
	content := filepath.Join(tmp, "content")
	outside := filepath.Join(tmp, "outside")
	for _, dir := range []string{content, outside} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(content, "link")); err != nil {
		t.Skipf("cannot create symbolic links: %v", err)
	}
	added := filepath.Join(tmp, "added.txt")
	if err := os.WriteFile(added, []byte("added"), 0644); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(tmp, "links.zip")
	if err := zipext.CreateFlat(content, zipPath); err != nil {
		t.Fatal(err)
	}
	// reachable through the link, as a nested archive
	if err := copyFile(zipPath, filepath.Join(outside, "nested.zip"), t); err != nil {
		t.Fatal(err)
	}

	sut := NewZipWriter(NewUI(VerbosityQuiet))
	for _, innerPath := range []string{"link/evil.txt", "link", "link/nested.zip#evil.txt"} {
		err := sut.Write(WriterRequest{FileToAdd: added, InnerPath: innerPath, ZipPath: zipPath, Force: true})
		if err == nil {
			t.Errorf("expected an error writing to %s, got nil", innerPath)
		}
	}
	if files.Exists(filepath.Join(outside, "evil.txt")) {
		t.Error("file written outside the archive")
	}

	if err := sut.Write(WriterRequest{FileToAdd: added, InnerPath: "dir/added.txt", ZipPath: zipPath}); err != nil {
		t.Fatal(err)
	}
	extracted, err := extractToTmp(t, zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(extracted, "link")); err != nil || target != outside {
		t.Errorf("link not preserved: target %q, error %v", target, err)
	}
	if !files.Exists(filepath.Join(extracted, "dir", "added.txt")) {
		t.Error("file not added")
	}
}

type testEntry struct {
	name    string
	method  uint16
	mode    os.FileMode
	content string
}

var old = time.Date(2020, 1, 2, 3, 4, 6, 0, time.UTC)

func buildZip(t *testing.T, prefix string, entries ...testEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteString(prefix)
	zw := zip.NewWriter(&b)
	zw.SetOffset(int64(len(prefix)))
	zw.SetComment("a comment")
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: e.method, Modified: old}
		h.SetMode(e.mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, e.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// readZip returns the entries and the comment, checking that they do not have unexpected dates.
func readZip(t *testing.T, data []byte, added string) ([]testEntry, string) {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	entries := []testEntry{}
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		if f.Name != added && !f.Modified.Equal(old) {
			t.Errorf("date of %s changed to %v", f.Name, f.Modified)
		}
		entries = append(entries, testEntry{f.Name, f.Method, f.Mode(), string(content)})
	}
	return entries, r.Comment
}

// addedFile writes a file named added.txt and an archive, returning their paths.
func addedFile(t *testing.T, archive []byte) (string, string) {
	t.Helper()
	dir := t.TempDir()
	file, zipPath := filepath.Join(dir, "added.txt"), filepath.Join(dir, "a.zip")
	if err := os.WriteFile(file, []byte("added"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipPath, archive, 0640); err != nil {
		t.Fatal(err)
	}
	return file, zipPath
}

func TestWritePreservesEntries(t *testing.T) {
	before := []testEntry{
		{"META-INF/MANIFEST.MF", zip.Deflate, 0644, "manifest"},
		{"lib/a.jar", zip.Store, 0600, "jar"},
		{"run.sh", zip.Deflate, 0755, "script"},
		{"empty/", zip.Store, os.ModeDir | 0755, ""},
	}
	for _, prefix := range []string{"", "#!/bin/sh\nPK\x03\x04 self-executing\n"} {
		file, zipPath := addedFile(t, buildZip(t, prefix, before...))
		if err := NewZipWriter(NewUI(VerbosityQuiet)).Write(WriterRequest{FileToAdd: file, InnerPath: "x/new.txt", ZipPath: zipPath}); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(data, []byte(prefix+"PK\x03\x04")) {
			t.Errorf("prefix %q not preserved", prefix)
		}
		after, comment := readZip(t, data, "x/new.txt")
		if len(after) != len(before)+1 || !reflect.DeepEqual(after[:len(before)], before) {
			t.Errorf("entries changed: %v", after)
		}
		if comment != "a comment" {
			t.Errorf("unexpected comment %q", comment)
		}
		if fi, err := os.Stat(zipPath); err != nil || (os.PathSeparator == '/' && fi.Mode().Perm() != 0640) {
			t.Errorf("permissions of the archive changed: %v %v", fi, err)
		}
	}
}

func TestWriteNestedKeepsPositionAndMethod(t *testing.T) {
	inner := buildZip(t, "", testEntry{"a.txt", zip.Deflate, 0644, "a"})
	outer := buildZip(t, "", testEntry{"lib/in.jar", zip.Store, 0600, string(inner)}, testEntry{"z.txt", zip.Deflate, 0644, "z"})
	file, zipPath := addedFile(t, outer)
	if err := NewZipWriter(NewUI(VerbosityQuiet)).Write(WriterRequest{FileToAdd: file, InnerPath: "lib/in.jar#a.txt", ZipPath: zipPath, Force: true}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(zipPath)
	entries, _ := readZip(t, data, "lib/in.jar")
	if len(entries) != 2 || entries[0].name != "lib/in.jar" || entries[0].method != zip.Store || entries[0].mode != 0600 {
		t.Fatalf("unexpected entries %v", entries)
	}
	nested, _ := readZip(t, []byte(entries[0].content), "a.txt")
	if len(nested) != 1 || nested[0].content != "added" {
		t.Errorf("unexpected nested entries %v", nested)
	}
}

func TestWriteTarget(t *testing.T) {
	archive := buildZip(t, "", testEntry{"docs/a.txt", zip.Deflate, 0644, "a"})
	tests := []struct {
		inner    string
		expected string
		fails    bool
	}{
		{inner: "new.txt", expected: "new.txt"},
		{inner: "/new.txt", expected: "new.txt"},
		{inner: "new/", expected: "new/added.txt"},
		{inner: "docs", expected: "docs/added.txt"},
		{inner: "", expected: "added.txt"},
		{inner: "../evil.txt", fails: true},
		{inner: "x/../../evil.txt", fails: true},
		{inner: "docs/a.txt/b", fails: true},
		{inner: "missing.jar#b", fails: true},
	}
	for _, tt := range tests {
		t.Run(tt.inner, func(t *testing.T) {
			file, zipPath := addedFile(t, archive)
			t.Chdir(filepath.Dir(file))
			err := NewZipWriter(NewUI(VerbosityQuiet)).Write(WriterRequest{FileToAdd: "added.txt", InnerPath: tt.inner, ZipPath: zipPath, NoOverwrite: true})
			data, _ := os.ReadFile(zipPath)
			if tt.fails {
				if err == nil || !bytes.Equal(data, archive) {
					t.Errorf("expected an error and the same archive, got error %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			entries, _ := readZip(t, data, tt.expected)
			if last := entries[len(entries)-1]; last.name != tt.expected || last.content != "added" {
				t.Errorf("unexpected entry %v", last)
			}
		})
	}
}

func TestWriteFailureKeepsArchive(t *testing.T) {
	archive := buildZip(t, "", testEntry{"a.txt", zip.Deflate, 0644, "a"})
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name    string
		ctx     context.Context
		request WriterRequest
		message string
	}{
		{"canceled", canceled, WriterRequest{InnerPath: "b"}, "canceled"},
		{"exists", context.Background(), WriterRequest{InnerPath: "a.txt", NoOverwrite: true}, "already exists"},
		{"exists in dry run", context.Background(), WriterRequest{InnerPath: "a.txt", NoOverwrite: true, DryRun: true}, "already exists"},
		{"dry run", context.Background(), WriterRequest{InnerPath: "b", DryRun: true}, ""},
		{"conflicting options", context.Background(), WriterRequest{InnerPath: "b", NoOverwrite: true, Force: true}, "together"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file, zipPath := addedFile(t, archive)
			tt.request.FileToAdd, tt.request.ZipPath = file, zipPath
			err := NewZipWriter(NewUI(VerbosityQuiet)).WriteContext(tt.ctx, tt.request)
			if (err != nil) != (tt.message != "") || (err != nil && !strings.Contains(err.Error(), tt.message)) {
				t.Errorf("unexpected error %v", err)
			}
			if data, _ := os.ReadFile(zipPath); !bytes.Equal(data, archive) {
				t.Error("archive changed")
			}
			if files, _ := os.ReadDir(filepath.Dir(zipPath)); len(files) != 2 {
				t.Errorf("temporary files left: %v", files)
			}
		})
	}
	file, zipPath := addedFile(t, []byte("not a zip"))
	err := NewZipWriter(NewUI(VerbosityQuiet)).Write(WriterRequest{FileToAdd: file, InnerPath: "b", ZipPath: zipPath, DryRun: true})
	if !errors.Is(err, zip.ErrFormat) || HintFor(err) != Hint("invalid_zip") {
		t.Errorf("unexpected error %v", err)
	}
}

func TestWriteCompressedDirectories(t *testing.T) {
	// As written by Java: a directory with the compressed form of no data, and a data descriptor.
	archive := buildZip(t, "", testEntry{"META-INF_", zip.Deflate, 0644, ""}, testEntry{"a.txt", zip.Deflate, 0644, "a"})
	archive = bytes.ReplaceAll(archive, []byte("META-INF_"), []byte("META-INF/"))
	if r, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive))); err != nil || r.File[0].CompressedSize64 == 0 {
		t.Fatalf("the directory has no compressed data, error %v", err)
	}
	file, zipPath := addedFile(t, archive)
	if err := NewZipWriter(NewUI(VerbosityQuiet)).Write(WriterRequest{FileToAdd: file, InnerPath: "META-INF/", ZipPath: zipPath}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := readZip(t, data, "META-INF/added.txt")
	if len(entries) != 3 || entries[0].name != "META-INF/" || entries[2].name != "META-INF/added.txt" {
		t.Errorf("unexpected entries %v", entries)
	}
}
