// gofmt -tabs=false -tabwidth=2 zip2.go

package main

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/enr/go-files/files"
	"github.com/enr/zipp/lib/zipext"
	"github.com/urfave/cli"

	"github.com/enr/zipp/lib/core"
)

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
	Verbose     bool
	Quiet       bool
	// Print writes only the archive path to Stdout, for use in scripts.
	Print  bool
	Stdout io.Writer
}

func mainAction(c *cli.Context) {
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
	} else {
		ui = core.NewUI(verbosity)
	}

	if len(c.Args()) < 1 {
		ui.Error(missingParamInputPath)
		ui.Errorf("Hint:  %s", core.Hint("missing_arg"))
		if !printPath {
			cli.ShowAppHelp(c)
		}
		os.Exit(3)
	}

	showHelp := func() {
		if !printPath {
			cli.ShowAppHelp(c)
		}
	}
	runConfig := runConfig{
		Args:        c.Args(),
		Noop:        c.Bool("noop"),
		OutputDir:   c.String("out"),
		Exclude:     c.StringSlice("exclude"),
		FollowLinks: c.Bool("follow-links"),
		Verbose:     c.Bool("verbose"),
		Quiet:       c.Bool("quiet"),
		Print:       printPath,
		Stdout:      os.Stdout,
	}
	os.Exit(run(runConfig, showHelp))
}

func run(c runConfig, showHelp func()) int {
	args := c.Args
	noop := c.Noop
	inputDirPath, err := resolveInputPath(args[0])
	if err != nil {
		ui.Errorf("Error reading input %s : %v", args[0], err)
		return 2
	}
	if !files.Exists(inputDirPath) {
		ui.Errorf("%s not found. exit", inputDirPath)
		ui.Errorf("Hint:  %s", core.Hint("file_not_found"))
		if !noop || c.Print {
			showHelp()
			return 3
		}
	}
	outputDirectory := c.OutputDir
	suffix := core.Timestamp()
	targetFilePath, err := resolveOutputPath(inputDirPath, suffix, outputDirectory)
	if noop && !c.Print {
		ui.Lifecyclef("Output file: %s", targetFilePath)
		if err != nil {
			ui.Errorf("Calling zipts in this way you have an error: %v", err)
		}
		return 0
	}
	if err != nil {
		ui.Errorf("Error %v", err)
		ui.Errorf("Hint:  %s", core.Hint("output_dir_not_found"))
		return 4
	}
	if noop {
		return printArchivePath(c.Stdout, targetFilePath)
	}
	ui.Confidentialf("Writing to: %s", targetFilePath)

	stopSpinner := func() {}
	if !c.Quiet && !c.Verbose {
		stopSpinner = core.StartSpinner(fmt.Sprintf("Compressing %s ...", filepath.Base(inputDirPath)))
	}

	err = zipext.CreateWithOptions(inputDirPath, targetFilePath, zipext.Options{
		Exclusions:     c.Exclude,
		FollowSymlinks: c.FollowLinks,
	})
	stopSpinner()

	if err != nil {
		ui.Errorf("Error creating %s : %v", targetFilePath, err)
		if files.Exists(targetFilePath) {
			os.Remove(targetFilePath)
		}
		return 5
	}
	ui.Successf("Completed %s", targetFilePath)
	if c.Print {
		return printArchivePath(c.Stdout, targetFilePath)
	}
	return 0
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
		cli.StringFlag{Name: "out, o", Usage: "output directory"},
		cli.StringSliceFlag{Name: "exclude, x", Usage: "exclude files matching regular expression (repeatable)"},
		cli.BoolFlag{Name: "follow-links, L", Usage: "archive the files symbolic links lead to, even outside the input directory, instead of the links"},
		core.CompletionFlag,
	}
	app.Action = core.Completion{
		Values: map[string]core.Suggestion{"out": core.SuggestDirectories},
		Args:   core.SuggestFiles,
	}.Action(func(c *cli.Context) error {
		mainAction(c)
		return nil
	})
	app.Run(os.Args)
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
	inputDirPath = filepath.FromSlash(inputDirPath)
	inputDirPath = strings.TrimRight(inputDirPath, string(os.PathSeparator))
	ui.Confidentialf("Resolved input path %s", inputDirPath)
	return inputDirPath, nil
}

func resolveOutputPath(inputPathArg, timestamp, outputDirectoryArg string) (string, error) {
	if outputDirectoryArg == "" {
		outputDirectoryArg = "."
	}
	outputDirectory, err := filepath.Abs(strings.TrimSpace(outputDirectoryArg))
	if err != nil {
		return "", err
	}
	inputPath, err := filepath.Abs(strings.TrimSpace(inputPathArg))
	if err != nil {
		return "", err
	}
	if outputDirectory == inputPath {
		outputDirectory = filepath.Dir(inputPath)
	}
	if !files.IsDir(outputDirectory) {
		return "", fmt.Errorf("Path %s not found. Output directory should exist", outputDirectory)
	}
	baseName := filepath.Base(inputPath)
	targetFilePath := baseName + "-" + timestamp + ".zip"
	targetFilePath = filepath.FromSlash(path.Join(outputDirectory, targetFilePath))
	ui.Confidentialf("Resolved output path: %s", targetFilePath)
	return targetFilePath, nil
}
