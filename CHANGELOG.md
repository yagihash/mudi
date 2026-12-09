# Changelog

## [v0.1.0](https://github.com/yagihash/mudi/compare/v0.0.1...v0.1.0) - 2026-12-09

### Features
- feat: add mudi doctor to check gh, herdr and claude by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/7
- feat: add GitHub client, fake GitHub and GetIssue by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/9
- feat: add SearchIssues and issue search in the fake GitHub by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/10
- feat: add ghauth to read the gh login token by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/11
- feat: add label and comment operations to the GitHub client by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/12
- feat: add sub-issue creation and listing to the GitHub client by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/13
- feat: add the TUI issue list model by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/15
- feat: add the issue body view and reload to the TUI by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/16
- feat: configure which issues mudi lists via a config file by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/14
- feat: locate or clone the local repository following ghq by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/21
- feat: launch Claude Code for an issue in a herdr worktree by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/20
- feat: open the issue list when mudi runs without arguments by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/22
- feat: embed the default system prompt for Claude Code by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/23
- feat: add handoff of an issue to Claude Code and its config keys by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/24
- feat: start work on the selected issue from the list by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/25
- feat(result): type claude's final JSON and add its JSON Schema by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/35
- feat(config): load config.toml and decide the target repository by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/36
### Bug Fixes
- fix: strip control characters from issue text shown in the TUI by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/26
- fix: use go-runewidth for TUI text width and fit tiny terminals by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/28
- fix: run TUI loads and handoffs in a cancellable context by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/27
- fix: tighten the hand-off to Claude Code by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/29
- fix: small cleanups from follow-ups (extra args, search truncation, tests) by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/30

## [v0.0.1](https://github.com/yagihash/mudi/commits/v0.0.1) - 2026-12-08

### Features
- feat: add cmd/mudi and the release workflow by @yagihash in https://github.com/yagihash/mudi/pull/3
