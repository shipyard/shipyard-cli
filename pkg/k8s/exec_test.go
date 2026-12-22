package k8s

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	utilexec "k8s.io/client-go/util/exec"
)

func TestExecOptionsAskForATTYOnlyFromATerminal(t *testing.T) {
	for _, tty := range []bool{true, false} {
		opts := execOptions("web", []string{"cat"}, tty)
		if opts.TTY != tty || !opts.Stdin || !opts.Stdout || !opts.Stderr {
			t.Fatalf("tty=%v: options = %+v, want TTY=%v with stdin, stdout and stderr", tty, opts, tty)
		}
		if opts.Container != "web" || strings.Join(opts.Command, " ") != "cat" {
			t.Fatalf("tty=%v: options = %+v, want container web running cat", tty, opts)
		}
	}
}

func TestStreamOptionsForPipedInputKeepStderrApartAndSkipTheTerminalSize(t *testing.T) {
	in := strings.NewReader("piped\n")
	var stdout, stderr strings.Builder

	opts := streamOptions(in, &stdout, &stderr, false)

	if opts.Stdin != in || opts.Stdout != &stdout || opts.Stderr != &stderr {
		t.Fatalf("streams = %+v, want the given stdin, stdout and stderr", opts)
	}
	if opts.Tty || opts.TerminalSizeQueue != nil {
		t.Fatalf("piped: Tty=%v TerminalSizeQueue=%v, want neither", opts.Tty, opts.TerminalSizeQueue)
	}
}

func TestStreamOptionsForATerminalAreUnchanged(t *testing.T) {
	opts := streamOptions(os.Stdin, os.Stdout, os.Stderr, true)

	if opts.Tty || opts.TerminalSizeQueue == nil {
		t.Fatalf("terminal: Tty=%v TerminalSizeQueue=%v, want the fixed size queue as before", opts.Tty, opts.TerminalSizeQueue)
	}
}

func TestExecResultGivesAPipedCommandItsExitCode(t *testing.T) {
	remote := fmt.Errorf("stream: %w", utilexec.CodeExitError{Err: errors.New("command terminated with exit code 3"), Code: 3})

	var exitErr *ExitError
	if err := execResult(remote, false); !errors.As(err, &exitErr) || exitErr.Code != 3 {
		t.Fatalf("piped: err = %v, want an ExitError with code 3", err)
	}
	if err := execResult(remote, true); err != remote {
		t.Fatalf("terminal: err = %v, want the stream error unchanged", err)
	}
	if err := execResult(nil, false); err != nil {
		t.Fatalf("success: err = %v, want nil", err)
	}
	other := errors.New("connection reset")
	if err := execResult(other, false); err != other {
		t.Fatalf("other error: err = %v, want it unchanged", err)
	}
}
