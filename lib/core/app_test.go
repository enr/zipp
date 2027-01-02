package core

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/urfave/cli"
)

func TestOptionsFirst(t *testing.T) {
	flags := []cli.Flag{
		cli.BoolFlag{Name: "quiet, q"},
		cli.StringFlag{Name: "out, o"},
		cli.StringSliceFlag{Name: "exclude, x"},
	}
	tests := []struct{ args, expected string }{
		{"c", "c"},
		{"c -q", "c -q"},
		{"c dir -q", "c -q -- dir"},
		{"c dir -x a -o out --exclude b", "c -x a -o out --exclude b -- dir"},
		{"c dir --out=x other", "c --out=x -- dir other"},
		{"c -q -- -o", "c -q -- -o"},
		{"c - -o", "c -o -- -"},
		{"c dir --unknown", "c --unknown -- dir"},
	}
	for _, tt := range tests {
		if actual := optionsFirst(flags, strings.Fields(tt.args)); !reflect.DeepEqual(actual, strings.Fields(tt.expected)) {
			t.Errorf("%s: expected %s, got %v", tt.args, tt.expected, actual)
		}
	}
}

func TestHumanSize(t *testing.T) {
	for size, expected := range map[uint64]string{0: "0 B", 999: "999 B", 1000: "1 kB", 999999: "1 MB", 1234567: "1.235 MB"} {
		if actual := HumanSize(size); actual != expected {
			t.Errorf("%d: expected %s, got %s", size, expected, actual)
		}
	}
}

func TestUIWithoutTerminalHasNoColors(t *testing.T) {
	var out bytes.Buffer
	u := &UI{Verbosity: VerbosityMedium, stdout: &out, stderr: &out}
	u.Error("error")
	u.Successf("done")
	u.Hint("")
	if out.String() != "error\ndone\n" {
		t.Errorf("unexpected output %q", out.String())
	}
}
