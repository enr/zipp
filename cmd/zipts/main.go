// gofmt -tabs=false -tabwidth=2 zip2.go

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/enr/go-files/files"
	"github.com/enr/zipp/lib/zipext"
	"github.com/urfave/cli"

	"github.com/enr/zipp/lib/core"
)

// manyRepeated is how many directories can be archived again, following links, before a warning.
const manyRepeated = 100

// maxSkippedShown is how many skipped files are listed, unless in verbose mode.
const maxSkippedShown = 10

const missingParamInputPath string = "Oops... I was expecting at least 1 argument: the path to zip."

var (
	ui              *core.UI
	versionTemplate = `%s
Revision: %s
Build date: %s
`
	appVersion = fmt.Sprintf(versionTemplate, core.Version, core.GitCommit, core.BuildTime)
)

type runConfig struct {
	Args      []string
	Noop      bool
	OutputDir string
	Exclude   []string
	// FollowLinks archives the files symbolic links lead to, in place of the links.
	FollowLinks bool
	// GitTracked archives only the files tracked by Git.
	GitTracked bool
	// Print writes only the archive path to Stdout, for use in scripts.
	Print  bool
	Stdout io.Writer
}

func mainAction(c *cli.Context) error {
	verbosity := core.VerbosityMedium
	if c.Bool("verbose") {
		verbosity = core.VerbosityVerbose
	}
	if c.Bool("quiet") {
		verbosity = core.VerbosityQuiet
	}
	printPath := c.Bool("print")
	if printPath {
		// stdout is reserved for the archive path
		if !c.Bool("verbose") {
			verbosity = core.VerbosityQuiet
		}
		ui = core.NewStderrUI(verbosity)
		// A script should know that something is missing from the archive.
		ui.Warnings = !c.Bool("quiet")
	} else {
		ui = core.NewUI(verbosity)
	}

	if len(c.Args()) < 1 {
		ui.Error(missingParamInputPath)
		ui.Hint(core.Hint("missing_arg"))
		if !printPath {
			cli.ShowAppHelp(c)
		}
		return cli.NewExitError("", 3)
	}

	if c.NArg() > 1 {
		return core.UsageError("expected one path to zip, got also %q", c.Args().Get(1))
	}
	runConfig := runConfig{
		Args:        c.Args(),
		Noop:        c.Bool("noop"),
		OutputDir:   c.String("out"),
		Exclude:     c.StringSlice("exclude"),
		FollowLinks: c.Bool("follow-links"),
		GitTracked:  c.Bool("git-tracked"),
		Print:       printPath,
		Stdout:      os.Stdout,
	}
	ctx, stop := core.InterruptContext()
	defer stop()
	if code := run(ctx, runConfig); code != 0 {
		return cli.NewExitError("", code)
	}
	return nil
}

func run(ctx context.Context, c runConfig) int {
	inputDirPath, err := resolveInputPath(c.Args[0])
	if err != nil {
		ui.Errorf("Error reading input %s : %v", c.Args[0], err)
		return 2
	}
	if !files.Exists(inputDirPath) {
		ui.Errorf("%s not found. exit", inputDirPath)
		ui.Hint(core.Hint("file_not_found"))
		if !c.Noop || c.Print {
			return 3
		}
	}
	targetFilePath, err := resolveOutputPath(inputDirPath, core.Timestamp(), c.OutputDir)
	if err == nil {
		warnOutputInside(c, inputDirPath, targetFilePath)
	}
	if c.Noop && !c.Print {
		if err != nil {
			ui.Errorf("Calling zipts in this way you have an error: %v", err)
			return 0
		}
		ui.Lifecyclef("Output file: %s", targetFilePath)
		return 0
	}
	if err != nil {
		ui.Errorf("Error %v", err)
		if errors.Is(err, fs.ErrNotExist) {
			ui.Hint(core.Hint("output_dir_not_found"))
		}
		return 4
	}
	if c.Noop {
		return printArchivePath(c.Stdout, targetFilePath)
	}
	filesToAdd, code := selectFiles(ctx, c, inputDirPath)
	if code != 0 {
		return code
	}
	targetFilePath, entries, err := createArchive(ctx, c, inputDirPath, targetFilePath, filesToAdd)
	if ctx.Err() != nil && err != nil {
		return interrupted()
	}
	if err != nil {
		ui.Errorf("Error creating %s : %v", targetFilePath, err)
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) && pathErr.Path == targetFilePath && errors.Is(err, fs.ErrPermission) {
			ui.Hint(core.Hint("output_not_writable"))
		}
		return 5
	}
	ui.Successf("Completed %s%s", targetFilePath, summary(targetFilePath, entries))
	if c.Print {
		return printArchivePath(c.Stdout, targetFilePath)
	}
	return 0
}

// selectFiles returns the files to archive, nil for all of them, or a non-zero exit code.
func selectFiles(ctx context.Context, c runConfig, inputPath string) ([]string, int) {
	if !c.GitTracked {
		return nil, 0
	}
	tracked, err := trackedFiles(ctx, inputPath)
	if ctx.Err() != nil {
		return nil, interrupted()
	}
	if err != nil {
		ui.Errorf("Error listing the files tracked by Git in %s : %v", inputPath, err)
		ui.Hint(core.Hint("git_tracked"))
		return nil, 2
	}
	return tracked, 0
}

func interrupted() int {
	ui.Error("Interrupted, no archive created")
	return core.ExitInterrupted
}

// createArchive archives the given files, or all of them if nil. It returns the path of the archive, which has a suffix if there is already one with the same
// timestamp, and the number of its entries.
func createArchive(ctx context.Context, c runConfig, inputPath string, outputPath string, files []string) (string, int, error) {
	entries, repeated := 0, 0
	skipped := []string{}
	options := zipext.Options{
		Exclusions:     c.Exclude,
		FollowSymlinks: c.FollowLinks,
		Files:          files,
		NoOverwrite:    true,
		Context:        ctx,
		Added: func(name string) {
			entries++
			ui.Confidentialf("Added %s", name)
		},
		Skipped: func(name string, reason string) {
			skipped = append(skipped, fmt.Sprintf("skipped %s: %s", name, reason))
		},
	}
	// Shown at once, and not at the end, because the archive could never be complete.
	options.Repeated = func(name string) {
		repeated++
		if repeated == manyRepeated {
			ui.Warnf("many directories are archived more than once because of links, such as %s: the archive could become very large, press Ctrl-C to stop", name)
		}
	}
	stopProgress := ui.Progress("Compressing %s ...", filepath.Base(inputPath))
	target := outputPath
	err := zipext.CreateWithOptions(inputPath, target, options)
	for i := 2; errors.Is(err, fs.ErrExist); i++ {
		target = withSuffix(outputPath, i)
		err = zipext.CreateWithOptions(inputPath, target, options)
	}
	stopProgress()
	warnSkipped(skipped)
	return target, entries, err
}

// warnSkipped shows the first skipped files: with links there can be thousands.
func warnSkipped(skipped []string) {
	for i, s := range skipped {
		if i == maxSkippedShown && ui.Verbosity < core.VerbosityVerbose {
			ui.Warnf("%d more files skipped, use --verbose to see them", len(skipped)-i)
			return
		}
		ui.Warnf("%s", s)
	}
}

func withSuffix(archivePath string, n int) string {
	return fmt.Sprintf("%s-%d.zip", strings.TrimSuffix(archivePath, ".zip"), n)
}

// summary describes the archive, or is empty if it can not be read.
func summary(archivePath string, entries int) string {
	fi, err := os.Stat(archivePath)
	if err != nil {
		return ""
	}
	noun := "entries"
	if entries == 1 {
		noun = "entry"
	}
	return fmt.Sprintf(" (%d %s, %s)", entries, noun, core.HumanSize(uint64(fi.Size())))
}

// printArchivePath writes the bare path, with no styling, so that it can be captured by scripts.
func printArchivePath(w io.Writer, archivePath string) int {
	if _, err := fmt.Fprintln(w, archivePath); err != nil {
		ui.Errorf("Error writing output path: %v", err)
		return 6
	}
	return 0
}

func main() {
	app := cli.NewApp()
	app.Name = "zipts"
	app.Version = appVersion
	app.Usage = "Creates zip archive named after the current timestamp."
	app.Flags = []cli.Flag{
		cli.BoolFlag{Name: "noop, N", Usage: "noop mode: print output path without creating the archive"},
		cli.BoolFlag{Name: "quiet, q", Usage: "quiet mode"},
		cli.BoolFlag{Name: "verbose, V", Usage: "verbose mode"},
		cli.BoolFlag{Name: "print, p", Usage: "print only the absolute path of the archive to stdout, for use in scripts"},
		cli.StringFlag{Name: "out, o", Usage: "output directory (defaults to the current one, or to the one containing the input if the input is the current one)"},
		cli.StringSliceFlag{Name: "exclude, x", Usage: "exclude files matching regular expression (repeatable)"},
		cli.BoolFlag{Name: "follow-links, L", Usage: "archive the files symbolic links lead to, even outside the input directory, instead of the links"},
		cli.BoolFlag{Name: "git-tracked, g", Usage: "archive only the files tracked by Git, as they are on disk"},
		core.CompletionFlag,
	}
	app.Action = core.Completion{
		Values: map[string]core.Suggestion{"out": core.SuggestDirectories},
		Args:   core.SuggestFiles,
	}.Action(mainAction)
	core.RunApp(app, os.Args)
}

func resolveInputPath(arg string) (string, error) {
	inputDirPath := strings.TrimSpace(arg)
	if inputDirPath == "" {
		inputDirPath = "."
	}
	inputDirPath, err := filepath.Abs(inputDirPath)
	ui.Lifecyclef("Zipping  %s", inputDirPath)
	if err != nil {
		return "", err
	}
	ui.Confidentialf("Resolved input path %s", inputDirPath)
	return inputDirPath, nil
}

// resolveOutputPath returns the path of the archive: in the output directory, by default the current one.
// The archive is never created in the directory to zip, where the next ones would include it:
// in that case it is placed next to the directory.
func resolveOutputPath(inputPathArg, timestamp, outputDirectoryArg string) (string, error) {
	explicit := strings.TrimSpace(outputDirectoryArg) != ""
	outputDirectory, err := filepath.Abs(strings.TrimSpace(outputDirectoryArg))
	if err != nil {
		return "", err
	}
	inputPath, err := filepath.Abs(strings.TrimSpace(inputPathArg))
	if err != nil {
		return "", err
	}
	outputInfo, err := os.Stat(outputDirectory)
	if err != nil {
		return "", fmt.Errorf("Output directory should exist: %w", err)
	}
	if !outputInfo.IsDir() {
		return "", fmt.Errorf("Path %s is not a directory", outputDirectory)
	}
	// Compared by identity because one of the two can be reached through a link.
	if inputInfo, err := os.Stat(inputPath); err == nil && os.SameFile(inputInfo, outputInfo) {
		outputDirectory = filepath.Dir(inputPath)
		if explicit {
			ui.Warnf("the output directory is the one to zip: the archive goes next to it, in %s", outputDirectory)
		}
	}
	baseName := filepath.Base(inputPath)
	if baseName == string(os.PathSeparator) {
		baseName = "root"
	}
	targetFilePath := filepath.Join(outputDirectory, baseName+"-"+timestamp+".zip")
	ui.Confidentialf("Resolved output path: %s", targetFilePath)
	return targetFilePath, nil
}

// warnOutputInside warns that the archives in the output directory are going to be archived.
func warnOutputInside(c runConfig, inputPath string, outputPath string) {
	if !c.GitTracked && isInside(filepath.Dir(outputPath), inputPath) {
		ui.Warnf("the output directory is inside the one to zip: the archives already there are added too, unless excluded with -x")
	}
}

func isInside(dir string, parent string) bool {
	rel, err := filepath.Rel(parent, dir)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}
