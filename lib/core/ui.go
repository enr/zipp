package core

import (
	"fmt"
	"io"
	"os"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/mattn/go-isatty"
)

// Verbosity levels for UI output.
const (
	VerbosityQuiet   = 0
	VerbosityMedium  = 1
	VerbosityVerbose = 2
)

var (
	styleError     = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	styleSuccess   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	styleWarning   = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	styleLifecycle = lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
	styleDim       = lipgloss.NewStyle().Faint(true)
)

// UI handles terminal output with verbosity levels and optional color.
type UI struct {
	Verbosity int
	stdout    io.Writer
	stderr    io.Writer
	// Warnings shows the warnings also in quiet mode.
	Warnings bool
	// stopProgress clears the indicator started by Progress.
	stopProgress func()
}

// NewUI returns a UI writing to os.Stdout/Stderr at the given verbosity level.
func NewUI(verbosity int) *UI {
	return &UI{
		Verbosity: verbosity,
		stdout:    os.Stdout,
		stderr:    os.Stderr,
	}
}

// NewStderrUI returns a UI writing every message to os.Stderr, for commands
// whose stdout is meant to be consumed by other programs.
func NewStderrUI(verbosity int) *UI {
	u := NewUI(verbosity)
	u.stdout = os.Stderr
	return u
}

// print writes a line, with colors only if they are wanted.
func (u *UI) print(w io.Writer, style lipgloss.Style, msg string) {
	if ColorEnabled(w) {
		msg = style.Render(msg)
	}
	fmt.Fprintln(w, msg)
}

// ColorEnabled reports whether colors can be used writing to w: it must be a terminal and NO_COLOR must not be set.
func ColorEnabled(w io.Writer) bool {
	return os.Getenv("NO_COLOR") == "" && isTerminal(w)
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && (isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd()))
}

// Progress shows an indicator on the terminal until the returned function is called, or a question is asked.
func (u *UI) Progress(format string, args ...interface{}) func() {
	if u.Verbosity == VerbosityMedium {
		u.stopProgress = StartSpinner(fmt.Sprintf(format, args...))
	}
	return u.clearProgress
}

// clearLine removes the indicator from the current line, without stopping it.
func (u *UI) clearLine() {
	if u.stopProgress != nil && isTerminal(u.stderr) {
		fmt.Fprint(u.stderr, "\r\033[K")
	}
}

func (u *UI) clearProgress() {
	if u.stopProgress != nil {
		u.stopProgress()
		u.stopProgress = nil
	}
}

// Error prints an error message to stderr.
func (u *UI) Error(msg string) {
	u.print(u.stderr, styleError, msg)
}

// Warnf formats and prints a warning to stderr, unless in quiet mode.
func (u *UI) Warnf(format string, args ...interface{}) {
	if u.Warnings || u.Verbosity >= VerbosityMedium {
		u.clearLine()
		u.print(u.stderr, styleWarning, "Warning: "+fmt.Sprintf(format, args...))
	}
}

// Hint prints a suggestion to stderr, unless it is empty.
func (u *UI) Hint(hint string) {
	if hint != "" {
		u.print(u.stderr, styleWarning, "Hint:  "+hint)
	}
}

// Errorf formats and prints an error message to stderr.
func (u *UI) Errorf(format string, args ...interface{}) {
	u.Error(fmt.Sprintf(format, args...))
}

// Successf formats and prints a success message when verbosity >= VerbosityMedium.
func (u *UI) Successf(format string, args ...interface{}) {
	if u.Verbosity >= VerbosityMedium {
		u.print(u.stdout, styleSuccess, fmt.Sprintf(format, args...))
	}
}

// Lifecyclef formats and prints a lifecycle message when verbosity >= VerbosityMedium.
func (u *UI) Lifecyclef(format string, args ...interface{}) {
	if u.Verbosity >= VerbosityMedium {
		u.print(u.stdout, styleLifecycle, fmt.Sprintf(format, args...))
	}
}

// Confidentialf formats and prints a dimmed message to stderr when verbosity >= VerbosityVerbose.
func (u *UI) Confidentialf(format string, args ...interface{}) {
	if u.Verbosity >= VerbosityVerbose {
		u.print(u.stderr, styleDim, fmt.Sprintf(format, args...))
	}
}

// IsInteractive reports whether the user can answer questions.
func IsInteractive() bool {
	return isatty.IsTerminal(os.Stdin.Fd()) || isatty.IsCygwinTerminal(os.Stdin.Fd())
}

func newForm(groups ...*huh.Group) *huh.Form {
	f := huh.NewForm(groups...)
	if !IsInteractive() {
		f = f.WithAccessible(true)
	}
	return f
}

// Confirm shows an interactive yes/no prompt. Returns the boolean result.
func (u *UI) Confirm(title string, defaultValue bool) (bool, error) {
	u.clearProgress()
	result := defaultValue
	err := newForm(
		huh.NewGroup(
			huh.NewConfirm().
				Title(title).
				Value(&result),
		),
	).Run()
	if err != nil {
		return defaultValue, err
	}
	return result, nil
}

// Input shows an interactive text input prompt. Returns the entered value or defaultValue if empty.
func (u *UI) Input(title, placeholder, defaultValue string) (string, error) {
	result := defaultValue
	err := newForm(
		huh.NewGroup(
			huh.NewInput().
				Title(title).
				Placeholder(placeholder).
				Value(&result),
		),
	).Run()
	if err != nil {
		return defaultValue, err
	}
	if result == "" {
		return defaultValue, nil
	}
	return result, nil
}

// Select shows an interactive selection prompt. Returns the selected value.
func (u *UI) Select(title string, options []string) (string, error) {
	var result string
	opts := make([]huh.Option[string], len(options))
	for i, o := range options {
		opts[i] = huh.NewOption(o, o)
	}
	err := newForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title(title).
				Options(opts...).
				Value(&result),
		),
	).Run()
	return result, err
}
