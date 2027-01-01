package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enr/zipp/lib/core"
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
	showHelp := func() {
		return
	}
	actual := run(runConfig, showHelp)
	if actual == 0 {
		t.Errorf("run(%v) got 0, expected error", runConfig.Args)
	}
}

func TestRunNoop(t *testing.T) {
	runConfig := runConfig{
		Args: []string{"notexists"},
		Noop: true,
	}
	showHelp := func() {
		return
	}
	actual := run(runConfig, showHelp)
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
			code := run(runConfig{
				Args:      []string{tt.input},
				OutputDir: tt.out,
				Noop:      tt.noop,
				Print:     true,
				Stdout:    &stdout,
			}, func() {})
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
