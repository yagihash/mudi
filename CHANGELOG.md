# Changelog

## [v0.13.4](https://github.com/yagihash/mudi/compare/v0.13.3...v0.13.4) - 2027-01-01

### Dependencies
- chore(deps): update yagihash/actions action to v0.4.2 by @renovate[bot] in https://github.com/yagihash/mudi/pull/255

## [v0.13.3](https://github.com/yagihash/mudi/compare/v0.13.2...v0.13.3) - 2026-12-29

### Dependencies
- chore(deps): update songmu/tagpr action to v1.22.1 by @renovate[bot] in https://github.com/yagihash/mudi/pull/251
- fix(deps): update module github.com/charmbracelet/x/ansi to v0.12.2 by @renovate[bot] in https://github.com/yagihash/mudi/pull/253

## [v0.13.2](https://github.com/yagihash/mudi/compare/v0.13.1...v0.13.2) - 2026-12-24

### Other changes
- fix: start sessions with the body the user read, and fix the review findings by @yagihash in https://github.com/yagihash/mudi/pull/249

## [v0.13.1](https://github.com/yagihash/mudi/compare/v0.13.0...v0.13.1) - 2026-12-24

### Features
- feat: show what the body hides before a session starts by @yagihash in https://github.com/yagihash/mudi/pull/245
- feat: read the issues from GitHub only when one of them changed by @yagihash in https://github.com/yagihash/mudi/pull/248
### Bug Fixes
- fix: read long lines of Markdown in linear time by @yagihash in https://github.com/yagihash/mudi/pull/230
- fix: show an empty list that comes with an unrelated error by @yagihash in https://github.com/yagihash/mudi/pull/231
- fix: refuse a result too long for GitHub so a retry can help by @yagihash in https://github.com/yagihash/mudi/pull/233
- fix: start over when claude no longer has the conversation by @yagihash in https://github.com/yagihash/mudi/pull/234
- fix: keep a retry that creates sub-issues to the session limit by @yagihash in https://github.com/yagihash/mudi/pull/235
- fix: lay out only the part of the Session log that is shown by @yagihash in https://github.com/yagihash/mudi/pull/237
- fix: always talk to github.com, whatever gh's default host is by @yagihash in https://github.com/yagihash/mudi/pull/239
- fix: count and name the sessions of issues that are not listed by @yagihash in https://github.com/yagihash/mudi/pull/240
- fix: serve the drafting claude only the paths a draft needs by @yagihash in https://github.com/yagihash/mudi/pull/241
- fix: keep an issue in review when its pull requests have no sub-issue by @yagihash in https://github.com/yagihash/mudi/pull/242
- fix: keep the records of a session readable by the user only by @yagihash in https://github.com/yagihash/mudi/pull/232
- fix: leave out an issue that can not be read, not the whole list by @yagihash in https://github.com/yagihash/mudi/pull/236
- fix: say when the query matches more issues than are listed by @yagihash in https://github.com/yagihash/mudi/pull/244
- fix: tell a live runner by a lock it holds, not by its pid alone by @yagihash in https://github.com/yagihash/mudi/pull/246
- fix: ask GitHub for as many sub-issues as there are, not always 50 by @yagihash in https://github.com/yagihash/mudi/pull/247
### Dependencies
- fix(deps): update module charm.land/bubbletea/v2 to v2.4.0 by @renovate[bot] in https://github.com/yagihash/mudi/pull/225
- fix(deps): update module charm.land/bubbletea/v2 to v2.4.1 by @renovate[bot] in https://github.com/yagihash/mudi/pull/227
### Other changes
- ci: run the Go job when an embedded file changes by @yagihash in https://github.com/yagihash/mudi/pull/228
- test: fix the data race in the runner tests, run CI with -race by @yagihash in https://github.com/yagihash/mudi/pull/229
- refactor: remove the unused clone and worktree set-up, fix stale docs by @yagihash in https://github.com/yagihash/mudi/pull/238
- test: wait for the draft's runner to end before faking a dead one by @yagihash in https://github.com/yagihash/mudi/pull/243

## [v0.13.0](https://github.com/yagihash/mudi/compare/v0.12.1...v0.13.0) - 2026-12-23

### Features
- feat: draft new issues with Claude from the screen by @yagihash in https://github.com/yagihash/mudi/pull/224
### Dependencies
- fix(deps): update module github.com/charmbracelet/x/ansi to v0.12.1 by @renovate[bot] in https://github.com/yagihash/mudi/pull/222

## [v0.12.1](https://github.com/yagihash/mudi/compare/v0.12.0...v0.12.1) - 2026-12-22

### Bug Fixes
- fix: read sub-issues in a second query to save GitHub rate limit by @yagihash in https://github.com/yagihash/mudi/pull/220

## [v0.12.0](https://github.com/yagihash/mudi/compare/v0.11.0...v0.12.0) - 2026-12-22

### Features
- feat: let Claude add sub-issues at any stage of a session by @yagihash in https://github.com/yagihash/mudi/pull/216
### Bug Fixes
- fix: ask less often and take new requests on Done issues in the prompt by @yagihash in https://github.com/yagihash/mudi/pull/217

## [v0.11.0](https://github.com/yagihash/mudi/compare/v0.10.2...v0.11.0) - 2026-12-21

### Features
- feat: add an On hold section for issues waiting on something other than a merge by @yagihash in https://github.com/yagihash/mudi/pull/214

## [v0.10.2](https://github.com/yagihash/mudi/compare/v0.10.1...v0.10.2) - 2026-12-21

### Bug Fixes
- fix: ask in mudi instead of commenting, keep PRs one per sub-issue by @yagihash in https://github.com/yagihash/mudi/pull/212

## [v0.10.1](https://github.com/yagihash/mudi/compare/v0.10.0...v0.10.1) - 2026-12-21

### Dependencies
- fix(deps): update module github.com/alecthomas/chroma/v3 to v3.1.1 by @renovate[bot] in https://github.com/yagihash/mudi/pull/207

## [v0.10.0](https://github.com/yagihash/mudi/compare/v0.9.1...v0.10.0) - 2026-12-21

### Features
- feat: keep issues with unfinished pull requests in review by @yagihash in https://github.com/yagihash/mudi/pull/210
### Other changes
- Remove cicd-sensor/cicd-sensor-action by @yagihash in https://github.com/yagihash/mudi/pull/208

## [v0.9.1](https://github.com/yagihash/mudi/compare/v0.9.0...v0.9.1) - 2026-12-19

### Bug Fixes
- fix: count sub-issues closed without a merge as done in PR progress by @yagihash in https://github.com/yagihash/mudi/pull/205

## [v0.9.0](https://github.com/yagihash/mudi/compare/v0.8.1...v0.9.0) - 2026-12-19

### Features
- feat: set the management issue's status to follow its session by @yagihash in https://github.com/yagihash/mudi/pull/203
- feat: let the user stop a running or queued session by @yagihash in https://github.com/yagihash/mudi/pull/204
### Dependencies
- chore(deps): update yagihash/actions action to v0.4.0 by @renovate[bot] in https://github.com/yagihash/mudi/pull/201

## [v0.8.1](https://github.com/yagihash/mudi/compare/v0.8.0...v0.8.1) - 2026-12-19

### Dependencies
- chore(deps): replace actions/attest-build-provenance action with actions/attest v4.2.2 by @renovate[bot] in https://github.com/yagihash/mudi/pull/196
- fix(deps): update github.com/alecthomas/chroma to v3 and migrate the code by @yagihash in https://github.com/yagihash/mudi/pull/199
### Other changes
- ci: replace actions/attest-build-provenance with actions/attest by @yagihash in https://github.com/yagihash/mudi/pull/195
- ci: follow the rename of jactionlint to arbitre by @yagihash in https://github.com/yagihash/mudi/pull/200

## [v0.8.0](https://github.com/yagihash/mudi/compare/v0.7.0...v0.8.0) - 2026-12-16

### Features
- feat(tui): lavender Markdown text, violet links, violet plan number badge by @yagihash in https://github.com/yagihash/mudi/pull/191
- feat(tui): right side at half the screen, move the border with < and > by @yagihash in https://github.com/yagihash/mudi/pull/192
### Bug Fixes
- fix(tui): put the terminal cursor at the caret of text inputs by @yagihash in https://github.com/yagihash/mudi/pull/193
### Dependencies
- chore(deps): update yagihash/actions action to v0.3.0 by @renovate[bot] in https://github.com/yagihash/mudi/pull/189

## [v0.8.0](https://github.com/yagihash/mudi/compare/v0.7.0...v0.8.0) - 2026-12-16

### Features
- feat(tui): lavender Markdown text, violet links, violet plan number badge by @yagihash in https://github.com/yagihash/mudi/pull/191
- feat(tui): right side at half the screen, move the border with < and > by @yagihash in https://github.com/yagihash/mudi/pull/192
### Dependencies
- chore(deps): update yagihash/actions action to v0.3.0 by @renovate[bot] in https://github.com/yagihash/mudi/pull/189

## [v0.7.0](https://github.com/yagihash/mudi/compare/v0.6.0...v0.7.0) - 2026-12-14

### Features
- feat(tui): open the open pull requests of the selected issue with p by @yagihash in https://github.com/yagihash/mudi/pull/185
- feat: move the caret in text inputs with the arrow keys by @yagihash in https://github.com/yagihash/mudi/pull/186
- feat: start a Done issue again from enter with a request by @yagihash in https://github.com/yagihash/mudi/pull/187
- feat: set labels and assignees of sub-issues from config.toml by @yagihash in https://github.com/yagihash/mudi/pull/188
### Other changes
- ci: list uncategorized changes under Other changes by @yagihash in https://github.com/yagihash/mudi/pull/182
- chore: stop managing this repository with cage by @yagihash in https://github.com/yagihash/mudi/pull/184

## [v0.6.0](https://github.com/yagihash/mudi/compare/v0.5.0...v0.6.0) - 2026-12-11

### Features
- feat(tui): show HTML tags in Markdown as their look by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/177
### Bug Fixes
- fix(tui): count a task list split by blank lines as one list by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/178
- fix(tui): keep list items whole around HTML block tags; tags in <code>/<kbd> are text by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/179
- fix(tui): keep words apart and items whole around block tags in list items by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/181

## [v0.5.0](https://github.com/yagihash/mudi/compare/v0.4.0...v0.5.0) - 2026-12-11

### Features
- feat(tui): leave a margin around every screen by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/163
- feat(tui): show Markdown in pink ink by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/164
- feat(tui): color fenced code blocks with chroma by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/166
### Bug Fixes
- fix(tui): multi-tick code spans, unclosed comments and narrow quotes in lists by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/154
- fix(tui): pair multi-tick code spans in inline text by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/157
- perf(tui): scan for the end of a comment once per text by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/158
- fix(tui): trim code span padding and scan for bold markers without copying by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/159
- fix(tui): make parseInline linear in the length of a line by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/160
- refactor(tui): one code span decision, linear proseLine by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/161
- fix(tui): draw Markdown the way G16 sets it by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/167
- fix(tui): bound chroma highlighting and reuse drawn Markdown by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/170

## [v0.4.0](https://github.com/yagihash/mudi/compare/v0.3.0...v0.4.0) - 2026-12-11

### Features
- feat: add a Markdown layout for plans (planMarkdown) by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/134
- feat: ask Claude to write plans in a fixed Markdown shape by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/135
- feat: lay the plan screen out like the mock by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/136
- feat: tell Claude to cut every stage of ordered work up front by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/138
- feat: grow the plan Markdown layout into renderMarkdown (inline forms) by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/141
- feat: render Markdown headings, nested lists, tasks, quotes, rules by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/142
- feat: render Markdown code blocks and tables by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/143
- feat(tui): show issue bodies and questions as Markdown by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/146
### Bug Fixes
- fix: reread the GitHub token periodically and on 401 by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/130
- fix: make the screen and the session runner reread the GitHub token by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/131
- fix: decide token origin once and read the token without holding the lock by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/133
- fix: stop claude's process group when it does not exit after its result by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/137
- fix: count open sub-issues without a PR in the list's PR column by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/139
- fix: do not wait on stdout after stopping claude; keep claude's own exit errors by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/140
- fix: limit rework's CI check to open PRs, pin next-step rework state by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/144
- fix: do not fail a run mudi stopped after its result (143, held stderr) by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/145
- fix(state): count a PR closing several sub-issues once by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/148
- fix: keep Markdown within very narrow widths by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/147
- fix(runner): do not fail a claude that exited 0 on its own after its result by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/149
- fix(tui): decide where HTML comments go in one place by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/150
- fix(tui): empty tasks, quotes in lists, cut code-box labels by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/151

## [v0.3.0](https://github.com/yagihash/mudi/compare/v0.2.0...v0.3.0) - 2026-12-11

### Features
- feat: answer a needs-input question on a full-screen screen by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/125

## [v0.2.0](https://github.com/yagihash/mudi/compare/v0.1.2...v0.2.0) - 2026-12-11

### Features
- feat: keep the line breaks of a pasted answer or fix request by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/98
- feat: style section headers and the selected row of the list by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/111
- feat: lay out the right side's PR list and tab rule like the mock by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/112
- feat: add the user's policy to a new session's first instruction by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/110
- feat: add the start screen's model and rendering by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/115
- feat: open the start screen from enter and start with its policy by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/116
- feat: leave sub-issues out of the list by default by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/114
### Bug Fixes
- fix: explain the fix heading in the system prompt, reject bad system-prompt.md by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/96
- fix: refuse a different request for an already queued issue by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/105
- fix: reload readAt from the wall clock; sleep-free tests by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/106
- fix: keep small-terminal screens readable (error wrap, grapheme cut, reload message) by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/103
- fix: address follow-ups of #103-#106 by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/108
- fix: start screen scroll clamp and retry wording by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/118
- fix: reject empty and unbalanced-parenthesis queries in config by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/122
- fix: validate list query under both backslash readings by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/123

## [v0.1.2](https://github.com/yagihash/mudi/compare/v0.1.1...v0.1.2) - 2026-12-10

### Bug Fixes
- fix: tell the launched Claude not to open a browser by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/93

## [v0.1.1](https://github.com/yagihash/mudi/compare/v0.1.0...v0.1.1) - 2026-12-10

### Bug Fixes
- fix: keep the typed revision text when RevisePlan fails by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/88
- fix: pass the prompt after -- and refuse to retry an unrecorded answer by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/87
- fix: keep Retry to max_sessions and stop sweep removing a just-started worktree by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/90
- fix: start a new session for a fix request after cleanup by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/91

## [v0.1.0](https://github.com/yagihash/mudi/compare/v0.0.1...v0.1.0) - 2026-12-10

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
- feat(workspace): create per-issue worktrees and the management clone idempotently by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/40
- feat(runner): run claude -p in a worktree and record the session by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/41
- feat(github): add labels and idempotent comments over REST by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/43
- feat(github): create sub-issues idempotently over REST by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/44
- feat(launch): start the runner detached and read the session state back by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/42
- feat(runner): write a done result to the management issue by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/47
- feat(runner): create sub-issues and resume the session with their URLs by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/48
- feat(session): record a queued session and read it back as Queued by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/45
- feat(launch): cap concurrent sessions and queue the rest by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/46
- feat: let a question say it is a plan by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/53
- feat: join listed issues with their worktree session records by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/57
- feat: record plans and answers to them on the issue by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/54
- feat: keep a small Done record outside the worktree and list it by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/59
- feat(board): add Sweep to record Done and remove the worktree of Done issues by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/60
- feat(sessionlog): turn stream-json output into Session log lines by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/61
- feat(runner): record answers and line times; add sessionlog.Load with you by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/62
- feat(tui): add the list model with sections, cursor, j/k/r/q by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/64
- feat(tui): add the top line, message line and key line by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/65
- feat(tui): add the right side with PR links and Session log / Body tabs by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/68
- feat(tui): wire enter, the input line and o to an Actions interface by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/70
- feat(actions): add the real screen actions and the embedded system prompt by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/72
- feat(reload): read every few seconds, fill free slots, sweep Done by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/73
- feat(mudi): open the screen when started without arguments by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/74
- feat(state): tell a plan from a question, and add the Rejected outcome by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/76
- feat(session,launch,done): record a rejected plan and read plans as plans by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/77
- feat(launch): approve, revise and reject a plan by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/79
- feat(prompt): let system-prompt.md in the config dir replace the default prompt by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/80
- feat(prompt): write the default system prompt in Japanese by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/81
- feat(tui): open the plan in a full-screen plan screen and answer it there by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/84
### Bug Fixes
- fix: strip control characters from issue text shown in the TUI by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/26
- fix: use go-runewidth for TUI text width and fit tiny terminals by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/28
- fix: run TUI loads and handoffs in a cancellable context by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/27
- fix: tighten the hand-off to Claude Code by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/29
- fix: small cleanups from follow-ups (extra args, search truncation, tests) by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/30
- fix(config,workspace): harden boundary checks and worktree repair by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/50
- fix(github): close gaps in GitHub reads and writes by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/52
- fix(result,runner): harden boundary checks on claude's output by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/51
- fix(launch): close gaps in runner, launch and session record by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/67
- fix(workspace,board): close review gaps in worktree repair, removal and sweep by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/69
- fix(tui): close small gaps of the screen found in review by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/78
- fix(tui): reopen the input with the typed text when sending fails by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/83
### Dependencies
- feat(tui): build one row of the issue list (columns, widths, colors) by @yagihash-cage-developer[bot] in https://github.com/yagihash/mudi/pull/63

## [v0.0.1](https://github.com/yagihash/mudi/commits/v0.0.1) - 2026-12-08

### Features
- feat: add cmd/mudi and the release workflow by @yagihash in https://github.com/yagihash/mudi/pull/3
