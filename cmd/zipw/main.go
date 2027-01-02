package main

import (
	"fmt"
	"os"

	"github.com/urfave/cli"
	"gopkg.in/yaml.v3"

	"github.com/enr/zipp/lib/core"
)

var (
	ui              *core.UI
	versionTemplate = `%s
Revision: %s
Build date: %s
`
	appVersion = fmt.Sprintf(versionTemplate, core.Version, core.GitCommit, core.BuildTime)
)

func main() {
	runApp(os.Args)
}

func mainAction(c *cli.Context) error {
	verbosity := core.VerbosityMedium
	if c.Bool("verbose") {
		verbosity = core.VerbosityVerbose
	}
	if c.Bool("quiet") {
		verbosity = core.VerbosityQuiet
	}
	ui = core.NewUI(verbosity)

	if c.NArg() > 0 {
		return core.UsageError("unexpected argument %q", c.Args().First())
	}
	params, err := loadParams(c)
	if err != nil {
		return err
	}
	params.DryRun = c.Bool("dry-run")
	params.Force = c.Bool("force")
	params.NoOverwrite = c.Bool("no-overwrite")

	ui.Confidentialf("Adding file=%s to zip=%s in path inner=%s", params.FileToAdd, params.ZipPath, params.InnerPath)

	ctx, stop := core.InterruptContext()
	defer stop()
	stopProgress := func() {}
	if !params.DryRun {
		stopProgress = ui.Progress("Updating %s ...", params.ZipPath)
	}
	err = core.NewZipWriter(ui).WriteContext(ctx, params)
	stopProgress()

	if ctx.Err() != nil && err != nil {
		ui.Errorf("Interrupted, %s not changed", params.ZipPath)
		return cli.NewExitError("", core.ExitInterrupted)
	}
	if err != nil {
		return exitError(1, core.HintFor(err), "Error adding %q to %q: %v", params.FileToAdd, params.ZipPath, err)
	}
	if !params.DryRun {
		ui.Successf("Completed %s", params.ZipPath)
	}
	return nil
}

func exitError(exitCode int, hint string, template string, args ...interface{}) error {
	ui.Errorf(template, args...)
	ui.Hint(hint)
	return cli.NewExitError("", exitCode)
}

// loadParams reads the parameters from the options, which prevail over those in the params file.
func loadParams(c *cli.Context) (core.WriterRequest, error) {
	params := core.WriterRequest{}
	paramsFile := c.String("params")
	interactive := c.String("file") == "" && paramsFile == ""

	if interactive {
		useParamsFile, _ := ui.Confirm("Do you want to use a params file?", true)
		if useParamsFile {
			paramsFile, _ = ui.Input("Which params file?", "zipw.yml", "zipw.yml")
		}
	}
	if paramsFile != "" {
		if err := readParamsFile(paramsFile, &params); err != nil {
			return params, err
		}
	}
	for name, param := range map[string]*string{"file": &params.FileToAdd, "zip": &params.ZipPath, "inner": &params.InnerPath} {
		if c.IsSet(name) {
			*param = c.String(name)
		}
	}
	if interactive && paramsFile == "" {
		params.FileToAdd, _ = ui.Input("Which file do you want to add?", "", "")
		if params.ZipPath == "" {
			params.ZipPath, _ = ui.Input("To which archive?", "", "")
		}
		if params.InnerPath == "" {
			params.InnerPath, _ = ui.Input("In which path inside the archive?", "the same of the file", "")
		}
	}
	return params, nil
}

func readParamsFile(paramsFile string, params *core.WriterRequest) error {
	content, err := os.ReadFile(paramsFile)
	if err != nil {
		return exitError(2, core.Hint("params_file_missing"), "Params file not found %s", paramsFile)
	}
	if err := yaml.Unmarshal(content, params); err != nil {
		return exitError(1, "", "Invalid params file %s: %v", paramsFile, err)
	}
	return nil
}

func runApp(args []string) {
	app := cli.NewApp()
	app.Name = "zipw"
	app.Usage = "Add files to zip"
	app.Version = appVersion

	app.Flags = []cli.Flag{
		cli.BoolFlag{Name: "quiet, q", Usage: "quiet mode"},
		cli.BoolFlag{Name: "verbose, V", Usage: "verbose mode"},
		cli.StringFlag{Name: "file, f", Value: "", Usage: "the file to add"},
		cli.StringFlag{Name: "zip, z", Value: "", Usage: "the zip archive to update"},
		cli.StringFlag{Name: "inner, i", Value: "", Usage: "path inside the archive (defaults to the file path; ending with / adds the file to that directory)"},
		cli.StringFlag{Name: "params, p", Value: "", Usage: "YAML file containing parameters: file, zip, inner"},
		cli.BoolFlag{Name: "dry-run, N", Usage: "print what would happen without modifying any file"},
		cli.BoolFlag{Name: "force", Usage: "overwrite existing entries without prompting"},
		cli.BoolFlag{Name: "no-overwrite", Usage: "abort with an error if the entry already exists"},
		core.CompletionFlag,
	}

	app.Action = core.Completion{
		Values: map[string]core.Suggestion{
			"file":   core.SuggestFiles,
			"zip":    core.SuggestArchives,
			"params": core.SuggestFiles,
		},
	}.Action(mainAction)
	core.RunApp(app, args)
}
