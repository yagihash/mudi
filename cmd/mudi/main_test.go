package main

import (
	"bytes"
	"testing"
)

func TestVersion(t *testing.T) {
	old := versionStamp
	versionStamp = "1.2.3"
	t.Cleanup(func() { versionStamp = old })

	for _, arg := range []string{"version", "-version", "--version"} {
		var out, errOut bytes.Buffer
		if code := run([]string{arg}, &out, &errOut); code != 0 {
			t.Fatalf("%s: exit code = %d, want 0", arg, code)
		}
		if got := out.String(); got != "mudi 1.2.3\n" {
			t.Errorf("%s: stdout = %q", arg, got)
		}
	}
}

func TestOtherArgsFail(t *testing.T) {
	for _, args := range [][]string{nil, {"doctor"}, {"version", "x"}} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code == 0 {
			t.Errorf("%q: exit code = 0, want non-zero", args)
		}
		if out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("%q: want message on stderr only, got stdout=%q stderr=%q", args, out.String(), errOut.String())
		}
	}
}
