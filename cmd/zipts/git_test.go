package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	args = append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "core.autocrlf=false"}, args...)
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

// repository creates a Git repository in a directory named "project".
func repository(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	dir := filepath.Join(t.TempDir(), "project")
	write(t, dir, "a.txt", "deleted.txt", "sub/è uno.txt", "sub/b.txt", "forced.log", "ignored.log")
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.log\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "add", ".")
	git(t, dir, "add", "-f", "forced.log")
	git(t, dir, "commit", "-qm", "first")
	if err := os.Remove(filepath.Join(dir, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "staged.txt", "sub/new.txt")
	git(t, dir, "add", "staged.txt")
	return dir
}

// zipTracked returns the sorted entries of the archive created with --git-tracked.
func zipTracked(t *testing.T, input string, exclude ...string) []string {
	t.Helper()
	var stdout bytes.Buffer
	code := run(context.Background(), runConfig{
		Args: []string{input}, OutputDir: t.TempDir(), GitTracked: true, Exclude: exclude, Print: true, Stdout: &stdout,
	})
	if code != 0 {
		t.Fatalf("got exit code %d", code)
	}
	names := entriesOf(t, strings.TrimSuffix(stdout.String(), "\n"))
	slices.Sort(names)
	return names
}

func assertNames(t *testing.T, actual []string, expected ...string) {
	t.Helper()
	if !slices.Equal(actual, expected) {
		t.Errorf("got %q, expected %q", actual, expected)
	}
}

func TestGitTracked(t *testing.T) {
	dir := repository(t)
	assertNames(t, zipTracked(t, dir), "project/.gitignore", "project/a.txt", "project/forced.log",
		"project/staged.txt", "project/sub/b.txt", "project/sub/è uno.txt")
	assertNames(t, zipTracked(t, filepath.Join(dir, "sub")), "sub/b.txt", "sub/è uno.txt")
	assertNames(t, zipTracked(t, dir, "/sub/$", `\.log$`), "project/.gitignore", "project/a.txt", "project/staged.txt")

	found, err := listGitFiles(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	assertNames(t, found.untracked, "sub/new.txt")
	assertNames(t, found.missing, "deleted.txt")

	// As in a hook of another repository.
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "other"))
	assertNames(t, zipTracked(t, filepath.Join(dir, "sub")), "sub/b.txt", "sub/è uno.txt")
}

func TestGitTrackedSubmodules(t *testing.T) {
	dir := repository(t)
	// Repositories added to another are in its index as submodules are.
	for _, name := range []string{"full", "empty"} {
		module := filepath.Join(dir, name)
		write(t, module, "m.txt")
		git(t, module, "init", "-q")
		git(t, module, "add", ".")
		git(t, module, "commit", "-qm", "module")
		git(t, dir, "add", name)
	}
	write(t, dir, "full/new.txt")
	if err := os.RemoveAll(filepath.Join(dir, "empty")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0755); err != nil {
		t.Fatal(err)
	}
	found, err := listGitFiles(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(found.tracked, "full/m.txt") || !slices.Contains(found.untracked, "full/new.txt") {
		t.Errorf("files of the submodule not found: %+v", found)
	}
	assertNames(t, found.emptySubmodules, "empty")

	// A damaged submodule must not be listed as part of the repository containing it.
	if err := os.Mkdir(filepath.Join(dir, "empty", ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := listGitFiles(context.Background(), dir); err == nil {
		t.Error("expected an error for a damaged submodule")
	}
}

func TestGitTrackedConflict(t *testing.T) {
	dir := repository(t)
	git(t, dir, "commit", "-qm", "staged")
	git(t, dir, "checkout", "-q", "-b", "other")
	for _, branch := range []string{"other", "main"} {
		git(t, dir, "checkout", "-q", branch)
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("changed in "+branch), 0644); err != nil {
			t.Fatal(err)
		}
		git(t, dir, "commit", "-qm", "change", "a.txt")
	}
	cmd := exec.Command("git", "-c", "user.name=test", "-c", "user.email=test@example.com", "merge", "other")
	cmd.Dir = dir
	if err := cmd.Run(); err == nil {
		t.Fatal("expected a conflict")
	}
	assertNames(t, zipTracked(t, dir, "/sub/", "log$", "gitignore$"), "project/a.txt", "project/staged.txt")
}

func TestGitTrackedErrors(t *testing.T) {
	dir := repository(t)
	write(t, dir, "untracked/a.txt")
	outside := project(t, "a.txt")
	for name, input := range map[string]string{
		"outside a repository": outside,
		"nothing tracked":      filepath.Join(dir, "untracked"),
		"file":                 filepath.Join(dir, "a.txt"),
	} {
		t.Run(name, func(t *testing.T) {
			out := t.TempDir()
			code := run(context.Background(), runConfig{Args: []string{input}, OutputDir: out, GitTracked: true})
			if code != 2 {
				t.Errorf("got exit code %d, expected 2", code)
			}
			if created, _ := os.ReadDir(out); len(created) != 0 {
				t.Errorf("archive created: %v", created)
			}
		})
	}
}
