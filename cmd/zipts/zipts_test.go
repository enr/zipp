package main

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enr/zipp/lib/core"
	"github.com/enr/zipp/lib/zipext"
)

func init() {
	if ui == nil {
		ui = core.NewUI(core.VerbosityQuiet)
	}
}

// used in OS specific tests
type inputs struct {
	arg string
	res string
}

// current working directory with "/" as file separator
func getCurrentDirectory() string {
	wd, _ := os.Getwd()
	return filepath.FromSlash(wd)
}

func TestRun(t *testing.T) {
	runConfig := runConfig{
		Args: []string{"notexists"},
		Noop: false,
	}
	actual := run(context.Background(), runConfig)
	if actual == 0 {
		t.Errorf("run(%v) got 0, expected error", runConfig.Args)
	}
}

func TestRunNoop(t *testing.T) {
	runConfig := runConfig{
		Args: []string{"notexists"},
		Noop: true,
	}
	actual := run(context.Background(), runConfig)
	if actual != 0 {
		t.Errorf("run(%v) noop, got %d, expected 0", runConfig.Args, actual)
	}
}

func TestRunPrint(t *testing.T) {
	input := t.TempDir()
	if err := os.WriteFile(filepath.Join(input, "a.txt"), []byte("a"), 0644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(input, "missing")
	tests := []struct {
		name    string
		input   string
		out     string
		noop    bool
		code    int
		created bool
	}{
		{name: "create", input: input, out: t.TempDir(), code: 0, created: true},
		{name: "noop", input: input, out: t.TempDir(), noop: true, code: 0},
		{name: "missing input", input: missing, out: t.TempDir(), code: 3},
		{name: "noop missing input", input: missing, out: t.TempDir(), noop: true, code: 3},
		{name: "missing output dir", input: input, out: missing, code: 4},
		{name: "noop missing output dir", input: input, out: missing, noop: true, code: 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout bytes.Buffer
			code := run(context.Background(), runConfig{
				Args:      []string{tt.input},
				OutputDir: tt.out,
				Noop:      tt.noop,
				Print:     true,
				Stdout:    &stdout,
			})
			if code != tt.code {
				t.Fatalf("got exit code %d, expected %d", code, tt.code)
			}
			if tt.code != 0 {
				if stdout.Len() != 0 {
					t.Errorf("expected empty stdout on error, got %q", stdout.String())
				}
				return
			}
			archive := strings.TrimSuffix(stdout.String(), "\n")
			if filepath.Dir(archive) != tt.out || filepath.Ext(archive) != ".zip" {
				t.Errorf("stdout is not just the archive path: %q", stdout.String())
			}
			_, err := os.Stat(archive)
			if created := err == nil; created != tt.created {
				t.Errorf("archive created: %v, expected %v", created, tt.created)
			}
		})
	}
}

func entriesOf(t *testing.T, archive string) []string {
	t.Helper()
	names := []string{}
	err := zipext.Walk(archive, func(f *zip.File, err error) error {
		if err == nil {
			names = append(names, f.Name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// project creates a directory named "project" containing a file with the given name.
func project(t *testing.T, file string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "project")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, file), []byte("a"), 0644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCreateArchiveDoesNotOverwrite(t *testing.T) {
	out := filepath.Join(t.TempDir(), "project-20270102030405.zip")
	first, _, err := createArchive(context.Background(), runConfig{}, project(t, "a.txt"), out, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := createArchive(context.Background(), runConfig{}, project(t, "b.txt"), out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first != out || filepath.Base(second) != "project-20270102030405-2.zip" {
		t.Errorf("unexpected paths %s and %s", first, second)
	}
	if names := entriesOf(t, first); len(names) != 1 || names[0] != "project/a.txt" {
		t.Errorf("first archive overwritten: %v", names)
	}
}

func TestResolveOutputPath(t *testing.T) {
	input := project(t, "a.txt")
	parent := filepath.Dir(input)
	sub := filepath.Join(input, "sub")
	other := t.TempDir()
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		cwd      string
		out      string
		expected string
	}{
		{"current is the input", input, "", parent},
		{"current is another", other, "", other},
		{"explicit current", other, ".", other},
		{"explicit input", other, input, parent},
		{"explicit input with slash", other, input + "/", parent},
		{"explicit current is the input", input, ".", parent},
		{"explicit parent", input, "..", parent},
		{"inside the input", other, sub, sub},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(tt.cwd)
			actual, err := resolveOutputPath(input, "1", tt.out)
			if err != nil {
				t.Fatal(err)
			}
			if actual != filepath.Join(tt.expected, "project-1.zip") {
				t.Errorf("got %s, expected it in %s", actual, tt.expected)
			}
		})
	}
	t.Run("through a link", func(t *testing.T) {
		link := filepath.Join(other, "link")
		if err := os.Symlink(input, link); err != nil {
			t.Skipf("cannot create symbolic links: %v", err)
		}
		actual, err := resolveOutputPath(link, "1", input)
		if err != nil || filepath.Dir(actual) != other {
			t.Errorf("got %s and error %v, expected it in %s", actual, err, other)
		}
	})
	t.Run("file", func(t *testing.T) {
		if _, err := resolveOutputPath(input, "1", filepath.Join(input, "a.txt")); err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Errorf("unexpected error %v", err)
		}
	})
}
