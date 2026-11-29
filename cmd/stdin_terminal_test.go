package cmd

import (
	"os"
	"testing"
)

// /dev/null is a character device but not a terminal: a command run with
// "< /dev/null" must read stdin (and find it empty), not open a prompt.
func TestStdinIsTerminal_DevNullIsNotATerminal(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	orig := os.Stdin
	os.Stdin = null
	defer func() { os.Stdin = orig }()
	if stdinIsTerminal() {
		t.Error("stdinIsTerminal() = true for " + os.DevNull)
	}
}
