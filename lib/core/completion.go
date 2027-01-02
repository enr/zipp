package core

import (
	"fmt"
	"io"
	"strings"

	"github.com/urfave/cli"
)

// CompletionFlag is the option printing the completion script for a shell.
var CompletionFlag = cli.StringFlag{Name: "completion", Usage: "print the completion script for a shell: bash, zsh or fish"}

// Suggestion is what a shell proposes for an argument.
type Suggestion struct {
	kind  suggestionKind
	words []string
}

type suggestionKind int

const (
	nothing suggestionKind = iota
	anyFile
	directory
	archive
	word
)

var (
	// SuggestNothing is for arguments that can not be completed.
	SuggestNothing = Suggestion{kind: nothing}
	// SuggestFiles proposes files and directories.
	SuggestFiles = Suggestion{kind: anyFile}
	// SuggestDirectories proposes only directories.
	SuggestDirectories = Suggestion{kind: directory}
	// SuggestArchives proposes zip files, in any of the extensions in archiveExtensions, and directories.
	SuggestArchives = Suggestion{kind: archive}
)

// SuggestWords proposes a fixed list of values.
func SuggestWords(words ...string) Suggestion {
	return Suggestion{kind: word, words: words}
}

var archiveExtensions = []string{"zip", "jar", "war", "ear"}

// Completion describes how shells complete a command.
// The options are taken from the command itself: here are only the suggestions for their values.
type Completion struct {
	// Values are the suggestions for the values of the options, by long name.
	Values map[string]Suggestion
	// Args is the suggestion for the arguments that are not options.
	Args Suggestion
}

// Action wraps the action of a command, printing the script if the completion option is set.
func (o Completion) Action(action func(*cli.Context) error) func(*cli.Context) error {
	return func(c *cli.Context) error {
		if !c.IsSet(CompletionFlag.Name) {
			return action(c)
		}
		if err := o.write(c.App.Writer, c.App.Name, c.App.Flags, c.String(CompletionFlag.Name)); err != nil {
			return cli.NewExitError(err.Error(), 2)
		}
		return nil
	}
}

// option is a command line option as seen by a shell.
type option struct {
	long       string
	short      string
	usage      string
	takesValue bool
	repeatable bool
	value      Suggestion
}

func (o Completion) options(flags []cli.Flag) []option {
	options := []option{}
	for _, f := range flags {
		opt := option{}
		for _, name := range strings.Split(f.GetName(), ",") {
			name = strings.TrimSpace(name)
			if len(name) == 1 {
				opt.short = name
			} else {
				opt.long = name
			}
		}
		if d, ok := f.(cli.DocGenerationFlag); ok {
			opt.usage = d.GetUsage()
			opt.takesValue = d.TakesValue()
		}
		_, opt.repeatable = f.(cli.StringSliceFlag)
		opt.value = o.Values[opt.long]
		if opt.long == CompletionFlag.Name {
			opt.value = SuggestWords("bash", "zsh", "fish")
		}
		options = append(options, opt)
	}
	return options
}

func (o Completion) write(w io.Writer, command string, flags []cli.Flag, shell string) error {
	options := o.options(flags)
	var script string
	switch shell {
	case "bash":
		script = bashScript(command, options, o.Args)
	case "zsh":
		script = zshScript(command, options, o.Args)
	case "fish":
		script = fishScript(command, options, o.Args)
	default:
		return fmt.Errorf("unsupported shell %q, expected bash, zsh or fish", shell)
	}
	_, err := io.WriteString(w, script)
	return err
}

// quote makes s a single quoted string for bash and zsh.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// The script does not require the bash-completion package, and works with the bash 3.2 of macOS.
func bashScript(command string, options []option, args Suggestion) string {
	var names []string
	var cases strings.Builder
	for _, opt := range options {
		var forms []string
		if opt.long != "" {
			forms = append(forms, "--"+opt.long)
		}
		if opt.short != "" {
			forms = append(forms, "-"+opt.short)
		}
		names = append(names, forms...)
		if opt.takesValue {
			fmt.Fprintf(&cases, "    %s) %s; return ;;\n", strings.Join(forms, "|"), bashSuggest(command, opt.value))
		}
	}
	return strings.NewReplacer(
		"{command}", command,
		"{cases}", cases.String(),
		"{names}", strings.Join(names, " "),
		"{args}", bashSuggest(command, args),
		"{archives}", "*."+strings.Join(archiveExtensions, "|*."),
	).Replace(`# bash completion for {command}

_{command}_suggest() {
  local line
  while IFS= read -r line; do
    COMPREPLY+=("$line")
  done < <(compgen "$@" -- "$cur")
}

_{command}_suggest_archives() {
  local line
  while IFS= read -r line; do
    case "$line" in
      {archives}) COMPREPLY+=("$line") ;;
      *) [[ -d "${line/#\~\//$HOME/}" ]] && COMPREPLY+=("$line") ;;
    esac
  done < <(compgen -f -- "$cur")
}

_{command}() {
  local cur="${COMP_WORDS[COMP_CWORD]}" prev="${COMP_WORDS[COMP_CWORD-1]}"
  COMPREPLY=()
  # bash splits --option=value in three words
  if [[ "$cur" == "=" ]]; then
    cur=""
  elif [[ "$prev" == "=" && "$COMP_CWORD" -gt 1 ]]; then
    prev="${COMP_WORDS[COMP_CWORD-2]}"
  fi
  case "$prev" in
{cases}  esac
  if [[ "$cur" == -* ]]; then
    _{command}_suggest -W "{names}"
    return
  fi
  {args}
}

complete -o filenames -F _{command} {command}
`)
}

func bashSuggest(command string, s Suggestion) string {
	suggest := "_" + command + "_suggest"
	switch s.kind {
	case anyFile:
		return suggest + " -f"
	case directory:
		return suggest + " -d"
	case archive:
		return suggest + "_archives"
	case word:
		return fmt.Sprintf(`%s -W "%s"`, suggest, strings.Join(s.words, " "))
	}
	return ":"
}

func zshScript(command string, options []option, args Suggestion) string {
	escapeUsage := strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`)
	var specs strings.Builder
	for _, opt := range options {
		var forms []string
		if opt.short != "" {
			forms = append(forms, "-"+opt.short)
		}
		if opt.long != "" {
			forms = append(forms, "--"+opt.long)
		}
		for _, form := range forms {
			// an option excludes its other form, unless it can be repeated
			spec := "(" + strings.Join(forms, " ") + ")"
			if opt.repeatable {
				spec = "*"
			}
			spec += form
			if opt.takesValue && strings.HasPrefix(form, "--") {
				spec += "="
			}
			spec += "[" + escapeUsage.Replace(opt.usage) + "]"
			if opt.takesValue {
				spec += ":" + opt.long + ":" + zshSuggest(opt.value)
			}
			fmt.Fprintf(&specs, " \\\n    %s", quote(spec))
		}
	}
	if args.kind != nothing {
		fmt.Fprintf(&specs, " \\\n    %s", quote("*:path:"+zshSuggest(args)))
	}
	return strings.NewReplacer("{command}", command, "{specs}", specs.String()).Replace(`#compdef {command}

_{command}() {
  _arguments{specs}
}

# The script can be sourced or saved as _{command} in a directory of fpath.
if [[ "${funcstack[1]}" == "_{command}" ]]; then
  _{command} "$@"
else
  compdef _{command} {command}
fi
`)
}

func zshSuggest(s Suggestion) string {
	switch s.kind {
	case anyFile:
		return "_files"
	case directory:
		return "_files -/"
	case archive:
		return `_files -g "*.(` + strings.Join(archiveExtensions, "|") + `)(-.)"`
	case word:
		return "(" + strings.Join(s.words, " ") + ")"
	}
	// a space accepts any value without suggestions
	return " "
}

func fishScript(command string, options []option, args Suggestion) string {
	escape := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	var b strings.Builder
	fmt.Fprintf(&b, "# fish completion for %s\n\n", command)
	if args.kind != anyFile {
		fmt.Fprintf(&b, "complete -c %s%s\n", command, fishSuggest(args))
	}
	for _, opt := range options {
		fmt.Fprintf(&b, "complete -c %s", command)
		if opt.short != "" {
			fmt.Fprintf(&b, " -s %s", opt.short)
		}
		if opt.long != "" {
			fmt.Fprintf(&b, " -l %s", opt.long)
		}
		if opt.takesValue {
			b.WriteString(" -r" + fishSuggest(opt.value))
		}
		fmt.Fprintf(&b, " -d '%s'\n", escape.Replace(opt.usage))
	}
	return b.String()
}

func fishSuggest(s Suggestion) string {
	switch s.kind {
	case anyFile:
		return " -F"
	case directory:
		return " -f -a '(__fish_complete_directories (commandline -ct))'"
	case archive:
		return ` -f -a '(__fish_complete_path (commandline -ct) | string match -r "^[^\t]*(?:/|\.(?:` +
			strings.Join(archiveExtensions, "|") + `))(?:\t.*)?\$")'`
	case word:
		return " -f -a '" + strings.Join(s.words, " ") + "'"
	}
	return " -f"
}
