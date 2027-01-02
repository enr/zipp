package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// gitLocalVariables tie git to a repository whatever the directory it runs in: they are set, for example, in hooks.
var gitLocalVariables = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_PREFIX", "GIT_CEILING_DIRECTORIES",
}

// submoduleMode is the mode of submodules in the index of a repository.
const submoduleMode = "160000"

// gitFiles are the files of a directory as known by Git, with slash separated paths relative to the directory.
type gitFiles struct {
	// tracked are the files in the index that exist on disk, including those of submodules.
	tracked []string
	// missing are the files in the index that are not on disk.
	missing []string
	// untracked are the files neither in the index nor ignored.
	untracked []string
	// emptySubmodules are the submodules whose files have not been downloaded.
	emptySubmodules []string
}

func listGitFiles(ctx context.Context, dirPath string) (gitFiles, error) {
	found := gitFiles{}
	err := found.addDirectory(ctx, dirPath, "", nil)
	if err == nil && len(found.tracked) == 0 {
		err = errors.New("no file tracked by Git")
	}
	return found, err
}

// addDirectory adds the files of a directory in a work tree, whose paths are prefixed.
// Submodules are listed running git in each of them, because git lists the untracked files only of one repository.
func (g *gitFiles) addDirectory(ctx context.Context, dirPath string, prefix string, env []string) error {
	index, err := gitList(ctx, dirPath, env, "--stage")
	if err != nil {
		return err
	}
	untracked, err := gitList(ctx, dirPath, env, "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	for _, name := range untracked {
		g.untracked = append(g.untracked, path.Join(prefix, name))
	}
	previous := ""
	for _, line := range index {
		// <mode> <object> <stage>\t<name>
		info, name, ok := strings.Cut(line, "\t")
		if !ok {
			return fmt.Errorf("unexpected output of git ls-files: %q", line)
		}
		// During a merge, files with conflicts are listed once for each version.
		if name == previous {
			continue
		}
		previous = name
		if err := g.addTracked(ctx, dirPath, prefix, name, strings.HasPrefix(info, submoduleMode+" ")); err != nil {
			return err
		}
	}
	return nil
}

func (g *gitFiles) addTracked(ctx context.Context, dirPath string, prefix string, name string, submodule bool) error {
	filePath := filepath.Join(dirPath, filepath.FromSlash(name))
	archived := path.Join(prefix, name)
	fi, err := os.Lstat(filePath)
	if err != nil || fi.IsDir() != submodule {
		g.missing = append(g.missing, archived)
		return nil
	}
	if !submodule {
		g.tracked = append(g.tracked, archived)
		return nil
	}
	if _, err := os.Lstat(filepath.Join(filePath, ".git")); err != nil {
		g.emptySubmodules = append(g.emptySubmodules, archived)
		return nil
	}
	// If the submodule is damaged, git must not use the repository containing it.
	return g.addDirectory(ctx, filePath, archived, []string{"GIT_CEILING_DIRECTORIES=" + filepath.Dir(filePath)})
}

// gitList runs git ls-files in a directory and returns the items it lists.
func gitList(ctx context.Context, dirPath string, env []string, args ...string) ([]string, error) {
	// The configuration of the repository can contain a program to run as file system monitor:
	// it is disabled, since archiving a directory should not run what is in it.
	args = append([]string{"-c", "core.fsmonitor=false", "ls-files", "-z"}, args...)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dirPath
	cmd.Env = append(slices.DeleteFunc(os.Environ(), isGitLocalVariable), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return nil, errors.New(strings.TrimPrefix(message, "fatal: "))
		}
		return nil, err
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), nil
}

func isGitLocalVariable(variable string) bool {
	name, _, _ := strings.Cut(variable, "=")
	return slices.ContainsFunc(gitLocalVariables, func(local string) bool { return strings.EqualFold(local, name) })
}

// trackedFiles returns the files to archive, warning about what is left out.
func trackedFiles(ctx context.Context, inputPath string) ([]string, error) {
	if fi, err := os.Stat(inputPath); err == nil && !fi.IsDir() {
		return nil, errors.New("--git-tracked requires a directory")
	}
	found, err := listGitFiles(ctx, inputPath)
	if err != nil {
		return nil, err
	}
	warnLeftOut(found.untracked, "not added to Git: use 'git add' to archive them")
	warnLeftOut(found.missing, "tracked by Git but missing from disk")
	for _, name := range found.emptySubmodules {
		ui.Warnf("skipped submodule %s: not downloaded, use 'git submodule update --init'", name)
	}
	return found.tracked, nil
}

func warnLeftOut(names []string, reason string) {
	if len(names) == 0 {
		return
	}
	noun := "files"
	if len(names) == 1 {
		noun = "file"
	}
	ui.Warnf("skipped %d %s %s", len(names), noun, reason)
	for _, name := range names {
		ui.Confidentialf("Skipped %s", name)
	}
}
