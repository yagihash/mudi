// Command mudi is a TUI to list GitHub issues and hand one to Claude Code in a herdr worktree.
package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
)

// versionStamp is set at build time by a release (-ldflags "-X main.versionStamp=1.2.3").
var versionStamp string

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "version", "-version", "--version":
		fmt.Fprintf(stdout, "mudi %s\n", version())
		return 0
	case "doctor":
		return doctor(stdout)
	case "help", "-h", "-help", "--help":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "mudi: unknown command %q\n", args[0])
		usage(stderr)
		return 2
	}
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: mudi <command>")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "commands:")
	fmt.Fprintln(w, "  version  print the version")
	fmt.Fprintln(w, "  doctor   check that gh, herdr and claude are on PATH")
	fmt.Fprintln(w, "  help     print this help")
}

// lookPath finds an executable on PATH; tests replace it.
var lookPath = exec.LookPath

// requiredCommands are the external CLIs mudi calls.
var requiredCommands = []string{"gh", "herdr", "claude"}

// doctor prints where each required command is, and returns 1 if any is missing.
func doctor(stdout io.Writer) int {
	code := 0
	for _, name := range requiredCommands {
		path, err := lookPath(name)
		if err != nil {
			fmt.Fprintf(stdout, "%s: not found\n", name)
			code = 1
			continue
		}
		fmt.Fprintf(stdout, "%s: %s\n", name, path)
	}
	return code
}

// version is versionStamp for a release, otherwise what the build information of Go knows.
func version() string {
	if versionStamp != "" {
		return versionStamp
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}
