package core

import "errors"

var hints = map[string]string{
	"file_not_found":       "check the path, or list the files with 'ls'",
	"usage":                "run the command with '--help' to see usage and examples",
	"missing_arg":          "run the command with '--help' to see usage and examples",
	"invalid_zip":          "verify the file is a valid ZIP archive with 'file <name>'",
	"entry_exists":         "use '--force' to overwrite it",
	"output_dir_not_found": "create the directory first with 'mkdir -p <path>'",
	"output_not_writable":  "choose another directory with '--out <path>'",
	"nested_zip_not_found": "check the nesting path with 'zipls <outer.zip>'",
	"git_tracked":          "to archive every file, run the command without '--git-tracked'",
	"params_file_missing":  "create a zipw.yml file or pass params via -f, -z and -i flags",
}

// Hint returns a user-facing suggestion string for the given error context key.
func Hint(key string) string {
	return hints[key]
}

type hintedError struct {
	error
	hint string
}

func (e hintedError) Unwrap() error {
	return e.error
}

// withHint adds to err the suggestion with the given key.
func withHint(key string, err error) error {
	return hintedError{err, Hint(key)}
}

// HintFor returns the suggestion for an error, empty if there is none.
func HintFor(err error) string {
	var hinted hintedError
	if errors.As(err, &hinted) {
		return hinted.hint
	}
	return ""
}
