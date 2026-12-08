# mudi

mudi is a TUI that lists the open GitHub issues, visible to your `gh` login session, that your configuration selects, and hands the one you pick to Claude Code, running in a herdr worktree pane.

> **Status:** under development. Listing issues and handing one to Claude Code work.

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
mudi           # open the issue list
mudi version   # print the version
mudi doctor    # check that gh, herdr and claude are on PATH
mudi help      # print the usage
```

Run without arguments, mudi reads the [configuration](#configuration), takes the token of your `gh` login session (`gh auth token`; run `gh auth login` first), and opens a list of the open issues the configuration selects. If the configuration or the token cannot be obtained, mudi prints the reason to stderr and exits with a non-zero status.

In the list or in an issue's description, press `s` to start work on the issue: mudi finds (or clones with `gh repo clone`) the issue's repository, opens a herdr worktree on the branch `mudi/issue-<number>` and starts Claude Code there with the system prompt. The result is shown in the footer and mudi stays open, so you can start another issue; a failure leaves you where you were.

## Configuration

mudi reads an optional JSON file at `$XDG_CONFIG_HOME/mudi/config.json` (`~/.config/mudi/config.json` when `XDG_CONFIG_HOME` is empty). Every key is optional; missing keys, or a missing file, mean the defaults. A malformed file or an unknown key is an error.

```json
{
  "base_query": "user:yagihash",
  "exclude_labels": ["needs_human", "unclear_description"],
  "ghq_root": "",
  "system_prompt_file": ""
}
```

- `base_query`: GitHub issue-search qualifiers that scope the listing (for example `user:octo`, `org:octo` or `repo:octo/a`). mudi adds `is:open is:issue` itself. The default is `user:yagihash`, which is provisional.
- `exclude_labels`: issues with any of these labels are not listed. The default is `needs_human` and `unclear_description`; `[]` excludes nothing.
- `ghq_root`: the root directory of the local clones; the clone of `owner/name` lives at `<ghq_root>/github.com/<owner>/<name>` and is created with `gh repo clone` when missing. Empty (the default) uses the output of `ghq root`.
- `system_prompt_file`: path of a file whose content replaces the embedded default system prompt that mudi appends to Claude Code's. Empty (the default) uses the embedded one. A missing file is an error when an issue is handed over.

## Development

```sh
go vet ./...
go test ./...
scripts/build-release-archives.sh 0.0.0-ci   # cross-builds the release archives into dist/
```

## License

MIT. See [LICENSE](LICENSE).
