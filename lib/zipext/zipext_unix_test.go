//go:build darwin || freebsd || linux || netbsd || openbsd

package zipext

import (
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
)

func TestCreateSkipsSpecialFiles(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	writeFile(t, filepath.Join(project, "a.txt"), "a")
	pipe := filepath.Join(project, "pipe")
	if err := syscall.Mkfifo(pipe, 0644); err != nil {
		t.Skipf("cannot create pipes: %v", err)
	}
	skipped := []string{}
	zipPath := filepath.Join(t.TempDir(), "out.zip")
	options := Options{Skipped: func(name string, _ string) { skipped = append(skipped, name) }}
	if err := CreateWithOptions(project, zipPath, options); err != nil {
		t.Fatal(err)
	}
	expected := map[string]string{"project/a.txt": "a"}
	if actual := zipContents(t, zipPath); !reflect.DeepEqual(actual, expected) {
		t.Errorf("expected %v, got %v", expected, actual)
	}
	if !reflect.DeepEqual(skipped, []string{"project/pipe"}) {
		t.Errorf("unexpected skipped files %v", skipped)
	}
	if err := Create(pipe, zipPath); err == nil {
		t.Error("expected an error creating a zip of a pipe, got nil")
	}
}
