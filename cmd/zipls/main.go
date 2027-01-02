package main

import (
	"archive/zip"
	"bufio"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/enr/go-files/files"
	"github.com/enr/zipp/lib/zipext"
	"github.com/mattn/go-isatty"
	"github.com/urfave/cli"

	"github.com/enr/zipp/lib/core"
)

const missingParamInputPath = "Oops... I was expecting at least 1 argument: the path to zip."

// maxLinkTarget is the longest link target to show.
const maxLinkTarget = 4096

var (
	versionTemplate = `%s
Revision: %s
Build date: %s
`
	stdout     = os.Stdout
	ui         = core.NewUI(core.VerbosityMedium)
	grepColor  = ""
	appVersion = fmt.Sprintf(versionTemplate, core.Version, core.GitCommit, core.BuildTime)

	styleGrepMatch = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
)

type entryInfo struct {
	name     string
	size     uint64
	modified time.Time
	// kind is file, dir or link; links also have a target.
	kind   string
	target string
}

var formats = []string{"text", "json", "csv"}

var sortOrders = []string{"none", "name", "size", "date"}

func main() {
	runApp(os.Args)
}

func mainAction(c *cli.Context) error {
	if len(c.Args()) < 1 {
		cli.ShowAppHelp(c)
		return exitError(3, core.Hint("missing_arg"), missingParamInputPath)
	}
	if c.NArg() > 1 {
		return core.UsageError("expected one archive, got also %q", c.Args().Get(1))
	}
	if by := c.String("sort"); !slices.Contains(sortOrders, by) {
		return core.UsageError("invalid sort order %q, expected one of: %s", by, strings.Join(sortOrders, ", "))
	}
	format := c.String("format")
	if !slices.Contains(formats, format) {
		return core.UsageError("invalid format %q, expected one of: %s", format, strings.Join(formats, ", "))
	}
	if c.Bool("names") && format != "text" {
		return core.UsageError("names and format can not be used together")
	}
	grepColor = c.String("grep")

	fileName := c.Args()[0]

	if !files.Exists(fileName) {
		return exitError(2, core.Hint("file_not_found"), "Error: file %q not found", fileName)
	}

	var entries []entryInfo
	err := zipext.Walk(fileName, func(f *zip.File, err error) error {
		if err != nil {
			return err
		}
		if entryRejected(c, f) {
			return nil
		}
		entries = append(entries, entryInfo{
			name:     f.Name,
			size:     f.UncompressedSize64,
			modified: f.Modified,
			kind:     entryType(f),
			target:   linkTarget(f),
		})
		return nil
	})

	if err != nil {
		return exitError(1, core.Hint("invalid_zip"), "error processing %s: %v", fileName, err)
	}

	sortEntries(entries, c.String("sort"), c.Bool("reverse"))
	if c.Bool("names") {
		format = "names"
	}
	if err := printEntries(entries, format, c.Bool("size"), c.Bool("time")); err != nil {
		return exitError(1, "", "error writing the output: %v", err)
	}
	return nil
}

func printEntries(entries []entryInfo, format string, showSize, showTime bool) error {
	out := bufio.NewWriter(stdout)
	switch format {
	case "names":
		printNames(out, entries)
	case "json":
		if err := printJSON(out, entries); err != nil {
			return err
		}
	case "csv":
		if err := printCSV(out, entries); err != nil {
			return err
		}
	default:
		printTable(out, entries, showSize, showTime)
	}
	return out.Flush()
}

func exitError(code int, hint string, format string, args ...interface{}) error {
	ui.Errorf(format, args...)
	ui.Hint(hint)
	return cli.NewExitError("", code)
}

func sortEntries(entries []entryInfo, by string, reverse bool) {
	var less func(i, j int) bool
	switch by {
	case "name":
		less = func(i, j int) bool { return entries[i].name < entries[j].name }
	case "size":
		less = func(i, j int) bool { return entries[i].size > entries[j].size }
	case "date":
		less = func(i, j int) bool { return entries[i].modified.After(entries[j].modified) }
	default:
		if reverse {
			slices.Reverse(entries)
		}
		return
	}
	if reverse {
		orig := less
		less = func(i, j int) bool { return orig(j, i) }
	}
	sort.SliceStable(entries, less)
}

// printNames writes only the names, for other programs to read: they are altered only to protect a terminal.
func printNames(out io.Writer, entries []entryInfo) {
	toTerminal := isatty.IsTerminal(stdout.Fd()) || isatty.IsCygwinTerminal(stdout.Fd())
	for _, e := range entries {
		name := e.name
		if toTerminal {
			name = printable(name)
		}
		fmt.Fprintln(out, name)
	}
}

// entryRecord is an entry in the formats for other programs.
type entryRecord struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Size      uint64 `json:"size"`
	SizeHuman string `json:"size_human"`
	IsDir     bool   `json:"is_dir"`
	Modified  string `json:"modified"`
	Target    string `json:"target,omitempty"`
}

func recordOf(e entryInfo) entryRecord {
	r := entryRecord{
		Name:      e.name,
		Type:      e.kind,
		Size:      e.size,
		SizeHuman: core.HumanSize(e.size),
		IsDir:     e.kind == "dir",
		Target:    e.target,
	}
	if !e.modified.IsZero() {
		r.Modified = e.modified.Format(time.RFC3339)
	}
	return r
}

func printJSON(out io.Writer, entries []entryInfo) error {
	records := make([]entryRecord, len(entries))
	for i, e := range entries {
		records[i] = recordOf(e)
	}
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(records)
}

func printCSV(out io.Writer, entries []entryInfo) error {
	w := csv.NewWriter(out)
	w.Write([]string{"name", "type", "size", "size_human", "is_dir", "modified", "target"})
	for _, e := range entries {
		r := recordOf(e)
		w.Write([]string{r.Name, r.Type, strconv.FormatUint(r.Size, 10), r.SizeHuman, strconv.FormatBool(r.IsDir), r.Modified, r.Target})
	}
	w.Flush()
	return w.Error()
}

func printTable(out io.Writer, entries []entryInfo, showSize, showTime bool) {
	if len(entries) == 0 {
		return
	}

	labels := make([]string, len(entries))
	nameWidth := len("NAME")
	for i, e := range entries {
		labels[i] = printable(e.name)
		if e.kind == "link" {
			labels[i] += " -> " + printable(e.target)
		}
		nameWidth = max(nameWidth, lipgloss.Width(labels[i]))
	}

	// Header
	header := fmt.Sprintf("%-*s", nameWidth, "NAME")
	if showSize {
		header += "  " + fmt.Sprintf("%-10s", "SIZE")
	}
	if showTime {
		header += "  " + fmt.Sprintf("%-16s", "MODIFIED")
	}
	header += "  TYPE"
	fmt.Fprintln(out, header)
	fmt.Fprintln(out, strings.Repeat("-", len(header)))

	// Rows: pad based on the width of the plain name so color codes don't break alignment
	useColor := core.ColorEnabled(stdout)
	for i, e := range entries {
		row := labels[i]
		if useColor && grepColor != "" {
			row = strings.ReplaceAll(row, grepColor, styleGrepMatch.Render(grepColor))
		}
		row += strings.Repeat(" ", nameWidth-lipgloss.Width(labels[i]))
		if showSize {
			sz := core.HumanSize(e.size)
			if e.kind == "dir" {
				sz = "-"
			}
			row += "  " + fmt.Sprintf("%-10s", sz)
		}
		if showTime {
			row += "  " + fmt.Sprintf("%-16s", e.modified.Format("2006-01-02 15:04"))
		}
		fmt.Fprintln(out, row+"  "+e.kind)
	}
}

// printable escapes the characters that could alter the terminal, such as those changing colors.
func printable(name string) string {
	var b strings.Builder
	for _, r := range name {
		if unicode.IsPrint(r) {
			b.WriteRune(r)
		} else {
			b.WriteString(strings.Trim(strconv.QuoteRune(r), "'"))
		}
	}
	return b.String()
}

func runApp(args []string) {
	app := cli.NewApp()
	app.Name = "zipls"
	app.Usage = "Read zip files"
	app.Version = appVersion

	app.Flags = []cli.Flag{
		cli.StringFlag{Name: "grep, g", Value: "", Usage: "filter entries containing pattern (highlighted in output)"},
		cli.StringFlag{Name: "exclude, e", Value: "", Usage: "exclude entries containing pattern"},
		cli.BoolFlag{Name: "dir, d", Usage: "show only directories"},
		cli.BoolFlag{Name: "size, s", Usage: "show file size"},
		cli.BoolFlag{Name: "time, t", Usage: "show modification time"},
		cli.BoolFlag{Name: "names, n", Usage: "print only the names, one per line, for use in scripts"},
		cli.StringFlag{Name: "format, f", Value: "text", Usage: "output format: text, json, csv"},
		cli.StringFlag{Name: "sort", Value: "none", Usage: "sort order: none, name, size, date"},
		cli.BoolFlag{Name: "reverse, r", Usage: "reverse sort order"},
		core.CompletionFlag,
	}

	app.Action = core.Completion{
		Values: map[string]core.Suggestion{
			"sort":   core.SuggestWords(sortOrders...),
			"format": core.SuggestWords(formats...),
		},
		Args: core.SuggestArchives,
	}.Action(mainAction)
	core.RunApp(app, args)
}

func isDirectory(f *zip.File) bool {
	return strings.HasSuffix(f.Name, "/") && f.UncompressedSize64 == 0
}

func entryRejected(c *cli.Context, f *zip.File) bool {
	grepWord := c.String("grep")
	if grepWord != "" && !strings.Contains(f.Name, grepWord) {
		return true
	}
	grepvWord := c.String("exclude")
	if grepvWord != "" && strings.Contains(f.Name, grepvWord) {
		return true
	}
	if c.Bool("dir") && !isDirectory(f) {
		return true
	}
	return false
}

func entryType(f *zip.File) string {
	switch {
	case isDirectory(f):
		return "dir"
	case f.Mode()&os.ModeSymlink != 0:
		return "link"
	}
	return "file"
}

// linkTarget returns where a link leads, or an empty string for other entries and for unreadable links.
func linkTarget(f *zip.File) string {
	if f.Mode()&os.ModeSymlink == 0 {
		return ""
	}
	r, err := f.Open()
	if err != nil {
		return ""
	}
	defer r.Close()
	target, err := io.ReadAll(io.LimitReader(r, maxLinkTarget))
	if err != nil {
		return ""
	}
	return string(target)
}
