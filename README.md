# mudi

> **Status:** being rebuilt. The previous implementation has been removed. `mudi` with no arguments opens the issue screen (it needs `gh` to be logged in, and a target repository: run it inside a clone of it, or set `repo` in `config.toml`); `mudi version` prints the version.

mudi will be a TUI that lists the issues of a single GitHub repository used for issue management and lets you hand a selected issue to a `claude -p` session that mudi runs in the background. Claude decides which repository to work in and clones it into the session's worktree; when Claude has a question, you answer it in mudi's screen. Writes back to the management repository (labels, comments, sub-issues) are performed by mudi from the JSON Claude returns.

## Installation

With Homebrew (the formula lives in [yagihash/homebrew-tap](https://github.com/yagihash/homebrew-tap)):

```sh
brew install yagihash/tap/mudi
```

With Go:

```sh
go install github.com/yagihash/mudi/cmd/mudi@latest
```

## Configuration

mudi reads `~/.config/mudi/config.toml` (or `$XDG_CONFIG_HOME/mudi/config.toml`). To replace the built-in system prompt given to Claude, put your own in `system-prompt.md` next to it; an unreadable or empty file is an error, not a fallback to the default.

## Development

```sh
go vet ./...
go test ./...
scripts/build-release-archives.sh 0.0.0-ci   # cross-builds the release archives into dist/
```

## License

MIT. See [LICENSE](LICENSE).
