# mudi

mudi is a TUI that lists the open GitHub issues collected in one repository and hands the one you pick to Claude Code, running in a herdr worktree.

> **Status:** under development. Right now the command only has `version` and `help`; the TUI itself is not there yet.

## Requirements

The following CLIs need to be installed:

- [`gh`](https://cli.github.com/)
- `herdr`
- [`claude`](https://docs.anthropic.com/en/docs/claude-code) (Claude Code)

## Installation

With Homebrew (the formula lives in [yagihash/homebrew-tap](https://github.com/yagihash/homebrew-tap)):

```sh
brew install yagihash/tap/mudi
```

With Go:

```sh
go install github.com/yagihash/mudi/cmd/mudi@latest
```

## Usage

```sh
mudi version   # print the version
mudi help      # print the usage
```

How mudi decides which repository an issue's work happens in is not decided yet.

## Development

```sh
go vet ./...
go test ./...
scripts/build-release-archives.sh 0.0.0-ci   # cross-builds the release archives into dist/
```

## License

MIT. See [LICENSE](LICENSE).
