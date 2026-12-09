// Command mudi is being rebuilt; for now it only prints its version.
package main

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
)

// versionStamp is set at build time by a release (-ldflags "-X main.versionStamp=1.2.3").
var versionStamp string

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 {
		switch args[0] {
		case "version", "-version", "--version":
			fmt.Fprintf(stdout, "mudi %s\n", version())
			return 0
		}
	}
	fmt.Fprintln(stderr, "mudi: being rebuilt; only `mudi version` is available for now")
	return 2
}

func version() string {
	if versionStamp != "" {
		return versionStamp
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}
