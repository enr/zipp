package core

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/urfave/cli"
)

// ExitUsage is the exit code for invalid options or arguments.
const ExitUsage = 2

// RunApp runs a command accepting options also after the arguments, and exits with an error if they are invalid.
func RunApp(app *cli.App, args []string) {
	app.OnUsageError = func(_ *cli.Context, err error, _ bool) error {
		return UsageError("%v", err)
	}
	if err := app.Run(optionsFirst(app.Flags, args)); err != nil {
		os.Exit(1)
	}
}

// UsageError is the error for a command called in the wrong way.
func UsageError(format string, args ...interface{}) error {
	return cli.NewExitError(fmt.Sprintf("Error: %s\nHint:  %s", fmt.Sprintf(format, args...), Hint("usage")), ExitUsage)
}

// optionsFirst moves the options before the other arguments, because the cli library stops at the first argument.
// As usual, what follows "--" is never an option.
func optionsFirst(flags []cli.Flag, args []string) []string {
	if len(args) == 0 {
		return args
	}
	takesValue := map[string]bool{}
	for _, opt := range (Completion{}).options(flags) {
		takesValue[opt.long] = opt.takesValue
		takesValue[opt.short] = opt.takesValue
	}
	options, others := []string{args[0]}, []string{}
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			others = append(others, args[i+1:]...)
			break
		}
		if len(arg) < 2 || arg[0] != '-' {
			others = append(others, arg)
			continue
		}
		options = append(options, arg)
		name := strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-")
		if takesValue[name] && i+1 < len(args) {
			i++
			options = append(options, args[i])
		}
	}
	if len(others) == 0 {
		return options
	}
	return append(append(options, "--"), others...)
}

// InterruptContext returns a context canceled by Ctrl-C or by a request of termination,
// so that incomplete files can be removed. A second signal stops the program at once.
func InterruptContext() (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop)
	return ctx, stop
}

// ExitInterrupted is the exit code of a command stopped by the user.
const ExitInterrupted = 130
