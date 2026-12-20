package main

import (
	"bytes"
	"strings"
	"testing"
)

// invoke runs the dispatcher with captured output.
func invoke(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	code = run(args, &outBuf, &errBuf)
	return code, outBuf.String(), errBuf.String()
}

func TestHelpExitCodes(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}} {
		code, stdout, stderr := invoke(t, args...)
		if code != exitOK {
			t.Errorf("run(%v) = %d, want 0 (stderr %q)", args, code, stderr)
		}
		if !strings.Contains(stdout, "Usage: sheidan") || !strings.Contains(stdout, "new <name>") {
			t.Errorf("run(%v) stdout missing usage:\n%s", args, stdout)
		}
	}
}

func TestUsageErrorsExit2(t *testing.T) {
	cases := [][]string{
		{},
		{"frobnicate"},
		{"new"},
		{"new", "one", "two"},
		{"build", "a", "b"},
		{"run", "a", "b"},
		{"help", "extra"},
		{"build", "-bogus"},
		{"new", "bad/name"},
	}
	for _, args := range cases {
		code, _, stderr := invoke(t, args...)
		if code != exitUsage {
			t.Errorf("run(%v) = %d, want 2 (stderr %q)", args, code, stderr)
		}
	}
	_, _, stderr := invoke(t, "frobnicate")
	if !strings.Contains(stderr, `unknown subcommand "frobnicate"`) {
		t.Errorf("unknown subcommand stderr = %q", stderr)
	}
}
