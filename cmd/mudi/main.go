// Command mudi is a TUI to list GitHub issues and hand one to Claude Code in a herdr worktree.
package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime/debug"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/ghauth"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/tui"
)

// versionStamp is set at build time by a release (-ldflags "-X main.versionStamp=1.2.3").
var versionStamp string

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return list(stderr)
	}
	switch args[0] {
	case "version", "-version", "--version":
		if len(args) > 1 {
			return extraArgs(args, stderr)
		}
		fmt.Fprintf(stdout, "mudi %s\n", version())
		return 0
	case "doctor":
		if len(args) > 1 {
			return extraArgs(args, stderr)
		}
		return doctor(stdout)
	case "help", "-h", "-help", "--help":
		if len(args) > 1 {
			return extraArgs(args, stderr)
		}
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "mudi: unknown command %q\n", args[0])
		usage(stderr)
		return 2
	}
}

// extraArgs reports arguments a command does not take.
func extraArgs(args []string, stderr io.Writer) int {
	fmt.Fprintf(stderr, "mudi: %s takes no arguments, got %q\n", args[0], args[1:])
	usage(stderr)
	return 2
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: mudi [command]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "With no command, mudi opens the list of issues selected by the configuration.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "commands:")
	fmt.Fprintln(w, "  version  print the version")
	fmt.Fprintln(w, "  doctor   check that gh, herdr and claude are on PATH")
	fmt.Fprintln(w, "  help     print this help")
}

// Seams for the issue list; tests replace them.
var (
	loadConfig = config.LoadDefault
	getToken   = func(ctx context.Context) (string, error) { return ghauth.Token(ctx, nil) }
	httpClient = http.DefaultClient
	// runner executes the external commands of the handoff.
	runner = ghauth.Runner(ghauth.ExecRunner)
	runTUI = func(src tui.Source, query string, handoff tui.Handoff) error {
		_, err := tea.NewProgram(tui.New(src, query, tui.WithHandoff(handoff)), tea.WithAltScreen()).Run()
		return err
	}
)

// list opens the issue list: it reads the configuration, takes the token of
// the gh login session, and runs the TUI on the query the configuration gives.
func list(stderr io.Writer) int {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(stderr, "mudi: %v\n", err)
		return 1
	}
	token, err := getToken(context.Background())
	if err != nil {
		fmt.Fprintf(stderr, "mudi: %v\n", err)
		return 1
	}
	if err := runTUI(github.New(httpClient, token), cfg.Query(), newHandoff(runner, cfg)); err != nil {
		fmt.Fprintf(stderr, "mudi: %v\n", err)
		return 1
	}
	return 0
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
