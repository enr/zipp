package core

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/urfave/cli"
)

// completionScript returns the script printed by a command with options of every kind.
func completionScript(t *testing.T, shell string) string {
	t.Helper()
	var out bytes.Buffer
	app := cli.NewApp()
	app.Name = "sample"
	app.Version = "1.0"
	app.Writer = &out
	app.Flags = []cli.Flag{
		cli.BoolFlag{Name: "quiet, q", Usage: "don't print [anything]"},
		cli.StringFlag{Name: "out, o", Usage: "output directory"},
		cli.StringFlag{Name: "zip", Usage: "archive"},
		cli.StringFlag{Name: "sort", Usage: "order"},
		cli.StringSliceFlag{Name: "exclude, x", Usage: "excluded (repeatable)"},
		CompletionFlag,
	}
	app.Action = Completion{
		Values: map[string]Suggestion{
			"out":  SuggestDirectories,
			"zip":  SuggestArchives,
			"sort": SuggestWords("name", "size"),
		},
		Args: SuggestFiles,
	}.Action(func(c *cli.Context) error {
		t.Error("action called printing the completion script")
		return nil
	})
	if err := app.Run([]string{"sample", "--completion", shell}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestCompletionSyntax(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			script := completionScript(t, shell)
			for _, name := range []string{"quiet", "out", "zip", "sort", "exclude", "completion", "help", "version"} {
				if !strings.Contains(script, name) {
					t.Errorf("option %s not found in script", name)
				}
			}
			if _, err := exec.LookPath(shell); err != nil || runtime.GOOS == "windows" {
				t.Skipf("%s not available", shell)
			}
			path := filepath.Join(t.TempDir(), "script")
			if err := os.WriteFile(path, []byte(script), 0644); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(shell, "-n", path).CombinedOutput(); err != nil {
				t.Errorf("invalid script: %v\n%s", err, out)
			}
		})
	}
}

func TestCompletionUnsupportedShell(t *testing.T) {
	err := Completion{}.write(&bytes.Buffer{}, "sample", nil, "tcsh")
	if err == nil || !strings.Contains(err.Error(), "tcsh") {
		t.Errorf("expected an error naming the shell, got %v", err)
	}
}

func TestBashCompletion(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil || runtime.GOOS == "windows" {
		t.Skip("bash not available")
	}
	dir := t.TempDir()
	for _, name := range []string{"my dir", "sub"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a.zip", "b.jar", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	script := completionScript(t, "bash") + `
COMP_WORDS=(sample "$@")
COMP_CWORD=$#
_sample
[[ ${#COMPREPLY[@]} -eq 0 ]] || printf '%s\n' "${COMPREPLY[@]}"
`
	tests := []struct {
		words    []string
		expected []string
	}{
		{[]string{"--q"}, []string{"--quiet"}},
		{[]string{""}, []string{"a.zip", "b.jar", "my dir", "notes.txt", "sub"}},
		{[]string{"-o", ""}, []string{"my dir", "sub"}},
		{[]string{"--out", "=", "s"}, []string{"sub"}},
		{[]string{"--zip", ""}, []string{"a.zip", "b.jar", "my dir", "sub"}},
		{[]string{"--sort", "="}, []string{"name", "size"}},
		{[]string{"-x", ""}, []string{}},
		{[]string{"--completion", ""}, []string{"bash", "fish", "zsh"}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.words, " "), func(t *testing.T) {
			cmd := exec.Command("bash", append([]string{"-c", script, "bash"}, tt.words...)...)
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			actual := strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' })
			sort.Strings(actual)
			if !reflect.DeepEqual(actual, tt.expected) {
				t.Errorf("expected %q, got %q", tt.expected, actual)
			}
		})
	}
}
