package cli

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The command table is the compiler's entire public surface. A command that
// silently stops being routed -- a renamed case, a dropped alias -- is
// invisible until someone's script breaks, so every documented name is pinned
// here.
//
// The list must stay exhaustive. #95's version of cli.go, written before
// validate-css, validate-conventions and version existed, dropped all three;
// the list here omitted them too, so only versioncmd's separate
// TestCommands_MatchCLISwitch (which compares the capability manifest against
// cli.go) caught it. Two independent checks of the same surface is the right
// number, but this one should not be the weaker of them.

func discard() *slog.Logger {
	return slog.New(slog.NewTextHandler(bytes.NewBuffer(nil), nil))
}

// captureOutput redirects stdout and stderr for the duration of fn.
// captureOutput redirects os.Stdout/os.Stderr to a pipe for the duration of
// fn and returns everything written.
//
// The drain MUST run concurrently with fn. An os.Pipe holds about 64 KiB; if
// the reader only starts after fn returns, any fn that writes more than that
// blocks forever on the write and fn never returns. That is not hypothetical
// here: `build`'s flag usage text is tens of kilobytes (every flag carries a
// paragraph of help), so a sequential drain deadlocks on `build` while passing
// on `serve`, and the failure presents as CI hanging with no output rather
// than as a test failure.
func captureOutput(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	origOut, origErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w

	drained := make(chan string, 1)
	go func() {
		var sb strings.Builder
		if _, copyErr := io.Copy(&sb, r); copyErr != nil {
			sb.WriteString("\n[capture read error: " + copyErr.Error() + "]")
		}
		drained <- sb.String()
	}()

	fn()

	os.Stdout, os.Stderr = origOut, origErr
	if closeErr := w.Close(); closeErr != nil {
		t.Fatalf("closing pipe: %v", closeErr)
	}
	out := <-drained
	if closeErr := r.Close(); closeErr != nil {
		t.Fatalf("closing read end: %v", closeErr)
	}
	return out
}

func TestDispatch_NoCommandPrintsUsageAndFails(t *testing.T) {
	var code int
	out := captureOutput(t, func() { code = Dispatch("website-compiler", nil, discard()) })

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(out, "Usage:") {
		t.Errorf("expected usage output, got:\n%s", out)
	}
}

func TestDispatch_HelpPrintsUsageAndSucceeds(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		t.Run(arg, func(t *testing.T) {
			var code int
			out := captureOutput(t, func() { code = Dispatch("website-compiler", []string{arg}, discard()) })

			if code != 0 {
				t.Errorf("exit code = %d, want 0 — asking for help is not an error", code)
			}
			if !strings.Contains(out, "Commands:") {
				t.Errorf("expected the command list, got:\n%s", out)
			}
		})
	}
}

func TestDispatch_UnknownCommandNamesItAndFails(t *testing.T) {
	var code int
	out := captureOutput(t, func() { code = Dispatch("website-compiler", []string{"buidl"}, discard()) })

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(out, "unknown command: buidl") {
		t.Errorf("expected the mistyped command echoed back, got:\n%s", out)
	}
	if !strings.Contains(out, "Usage:") {
		t.Errorf("expected usage after an unknown command, got:\n%s", out)
	}
}

// Every documented command must be routed. Each is invoked with a flag that
// makes it fail fast — the point is that it REACHED the sub-command, which an
// unrouted name never would (that path prints "unknown command" instead).
func TestDispatch_EveryDocumentedCommandIsRouted(t *testing.T) {
	for _, cmd := range []string{
		"build", "compile",
		"serve", "web",
		"validate-site-data",
		"validate-assets",
		"export-site-data",
		"validate-css",
		"validate-conventions",
		"validate-sanity",
		"check-lang-parity",
		"test-output",
		"version",
	} {
		t.Run(cmd, func(t *testing.T) {
			out := captureOutput(t, func() {
				Dispatch("website-compiler", []string{cmd, "-definitely-not-a-real-flag"}, discard())
			})
			if strings.Contains(out, "unknown command") {
				t.Errorf("%q is not routed by the command table", cmd)
			}
		})
	}
}

// Aliases must reach the same command, not merely be accepted.
func TestDispatch_AliasesReachTheSameCommand(t *testing.T) {
	for _, pair := range [][2]string{{"build", "compile"}, {"serve", "web"}} {
		t.Run(pair[0]+"/"+pair[1], func(t *testing.T) {
			outA := captureOutput(t, func() {
				Dispatch("x", []string{pair[0], "-definitely-not-a-real-flag"}, discard())
			})
			outB := captureOutput(t, func() {
				Dispatch("x", []string{pair[1], "-definitely-not-a-real-flag"}, discard())
			})
			if outA != outB {
				t.Errorf("%q and %q produced different output; they should be aliases:\n%s\n---\n%s",
					pair[0], pair[1], outA, outB)
			}
		})
	}
}

func TestDispatch_ReturnsOneWhenTheCommandFails(t *testing.T) {
	var code int
	captureOutput(t, func() {
		// An unresolvable website root makes the build fail immediately.
		code = Dispatch("website-compiler", []string{
			"build", "-website-root", filepath.Join(t.TempDir(), "absent"),
		}, discard())
	})
	if code != 1 {
		t.Errorf("exit code = %d, want 1 when the command returns an error", code)
	}
}

func TestPrintUsage_NamesTheProgramAndEveryCommand(t *testing.T) {
	out := captureOutput(t, func() { printUsage("my-program-name") })

	if !strings.Contains(out, "my-program-name") {
		t.Errorf("usage does not name the program:\n%s", out)
	}
	for _, cmd := range []string{
		"build", "serve", "export-site-data", "validate-site-data",
		"validate-assets", "validate-css", "validate-conventions",
		"validate-sanity", "check-lang-parity", "test-output", "version",
	} {
		if !strings.Contains(out, cmd) {
			t.Errorf("usage does not document %q:\n%s", cmd, out)
		}
	}
}
