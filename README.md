# mudi

`mudi` is a TUI that lists the issues of a single GitHub repository used for issue management and lets you hand a selected issue to a `claude -p` session that mudi runs in the background. Claude decides which repository to work in and clones it into the session's worktree. When Claude has a question, you answer it in mudi's screen. Writes back to the management repository (labels, comments, sub-issues) are performed by mudi from the JSON Claude returns.

## Requirements

- `gh`, logged in (`gh auth login`)
- `claude` on your `PATH`
- `git`

## Usage

```sh
mudi           # open the issue screen
mudi version   # print the version
```

The management repository is the GitHub repository of the clone you start mudi in (its `origin` remote). Outside such a clone, mudi uses `repo` from `config.toml`; if neither exists, it exits with an error.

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

mudi reads `~/.config/mudi/config.toml` (or `$XDG_CONFIG_HOME/mudi/config.toml`). A missing file means the defaults; unknown keys and invalid values are errors.

| Key            | Default                | Meaning |
| -------------- | ---------------------- | ------- |
| `repo`         | unset                  | Management repository as `owner/name`, used when mudi is not started inside a clone of a GitHub repository. |
| `query`        | `is:open assignee:@me no:parent-issue` | GitHub issue search qualifiers selecting the issues to list. The default leaves out sub-issues. |
| `max_sessions` | `3`                    | How many `claude` sessions run at once (1 or more); the rest are queued. |
| `model`        | unset                  | Model passed to `claude` with `--model`. When unset or empty, `--model` is not passed. |
| `issue_labels` | unset (no labels)      | Labels put on the issue mudi creates from a draft (`n`). |
| `issue_assignees` | `["@me"]`           | Users that issue is assigned to. `@me` is the user of the token. `[]` assigns nobody. |
| `sub_issue_labels` | unset (no labels)  | Labels put on each sub-issue mudi creates. |
| `sub_issue_assignees` | `["@me"]`       | Users each sub-issue mudi creates is assigned to. `@me` is the user of the token. `[]` assigns nobody. |

```toml
repo = "yourname/issues"
query = "is:open assignee:@me label:ready"
max_sessions = 2
model = "sonnet"
issue_labels = ["ready"]
issue_assignees = ["@me"]
sub_issue_labels = ["mudi"]
sub_issue_assignees = ["@me"]
```

`query` is sent to GitHub's advanced issue search (GraphQL `search(type: ISSUE_ADVANCED)`), so write it in that syntax: it reads `AND`, `OR` and parentheses, and understands qualifiers such as `no:parent-issue`, which the legacy search silently ignores. mudi wraps it in parentheses after `repo:`, so an `OR` stays inside the management repository. mudi refuses an empty `query` and one whose parentheses do not pair up (outside double quotes) when it reads the config file. Because it is not known whether GitHub treats a backslash inside double quotes as an escape, a `query` must be well formed under both readings: `"a\" x) OR (y"` is refused. A `query` in the config file replaces the default entirely, including `no:parent-issue`.

An issue you create with `n` is listed only when it matches `query`. If `query` asks for a label (`label:ready` above), put that label in `issue_labels` too; mudi does not work it out from `query`. The same goes for `issue_assignees` and `assignee:`.

The four keys for labels and assignees follow the same rules, described here for sub-issues. `sub_issue_labels` and `sub_issue_assignees` are sent with the request that creates the sub-issue, not added afterwards. mudi refuses an empty name, a name with a control character, and a name listed twice (ignoring case); whether a name exists is left to GitHub. Setting labels and assignees on a new issue needs push access to the management repository; without it GitHub creates the issue but silently drops them. With push access, a label that does not exist yet may be created by GitHub, and an assignee who cannot be assigned in the repository (no such user, or no access to it) makes GitHub refuse the request: the sub-issue is not created, the session's result is not written, and mudi's error names the assignees. An issue that was created but could not be linked to its parent is linked on a retry as it is: the labels and assignees are not put on it again. Like `model`, these keys are read when mudi starts and are given to each session it starts.

Because sub-issues are assigned to you by default, a custom `query` with `assignee:@me` should keep `no:parent-issue`, or the sub-issues mudi creates are listed too.

To replace the built-in system prompt given to Claude, put your own in `system-prompt.md` next to `config.toml`; an unreadable or empty file is an error, not a fallback to the default. The prompt of the Claude that drafts new issues is replaced the same way with `draft-prompt.md`. Put your own habits there, such as a section every issue should have (for example, a review to run before opening a pull request). Your file has to say what the built-in one ([internal/prompt/draft-prompt.md](internal/prompt/draft-prompt.md)) does about the JSON to return and the `github_get` tool.

## Screen

The list has five sections, in this order: **In review**, **On hold**, **Not started**, **In progress**, **Done**. The right side shows the session log of the selected issue, or its body.

An issue whose session ended is **In review** while any of its pull requests is not done yet (it is open, or closed without merging while a sub-issue it closes is still open), whatever the session ended with: it waits for a merge. Without such a pull request it is **On hold** when it waits for something else: the session opened pull requests or commented and Claude said what it waits for (another piece of work, an outside event, a date; shown as **Waiting for** on the right side), or the session opened pull requests and an open sub-issue has no pull request yet (a later stage of ordered work). A session that ended as needing a human or as unclear is never On hold: it goes back to you. Otherwise it is **In review** when the session opened pull requests and a sub-issue is still open, or when it reported pull requests but the issue has no sub-issue (mudi follows a pull request only through the sub-issue it closes, so it can not see these merge; the right side names them, and the issue leaves the list when you close it), and **Done** when not. A pull request is done when it is merged or every sub-issue it closes is closed. A failed or stopped session stays **In progress**, and a rejected plan stays **Done** even with an open pull request, because nothing can be started over it.

Each row shows the issue number, the title, the session (running, queued, needs input, ended), the result, the pull requests and the sub-issues. The result is what the last session did other than opening pull requests: **Commented**, **Needs human**, **Unclear**, **Failed**, **Stopped** or **Rejected**; it is empty for a session that opened pull requests. Whether there are pull requests and how far they are is the pull request column's alone: `open` while none is done, `x/y done` once some are (y counts the pull requests and the open sub-issues that have none yet). The session log on the right still says when a session ended with **PRs opened**.

The top line counts the sessions that run and wait (`2/3 running, 1 queued`). A session keeps running, or waiting for a slot, when its issue leaves the list (it was closed, or no longer matches the query): the top line counts it too and names the issue (`not listed: #12`). Such an issue has no row, so to stop its session, make the issue match the query again.

| Key | Action |
| --- | ------ |
| `j` / `k`, arrows | Move the selection |
| `enter` | Depends on the section: start a session (Not started); answer Claude's question (In progress, waiting for input); open the plan screen (In progress, stopped with a plan); retry (In progress, failed); give the next instruction (In progress, stopped); request changes (In review, On hold); start a new session with a request (Done, except a rejected plan) |
| `n` | Draft a new issue with Claude, or open the draft there is (see [New issue](#new-issue)) |
| `s` | Stop the session of the selected issue when it is running or queued, after asking on the message line (`y` stops, any other key cancels) |
| `tab` | Switch the right side between the session log and the issue body |
| `<` / `>` | Move the border between the list and the right side left (a wider right side) or right, by 5% of the terminal (shown when the terminal is wide enough for the right side). The right side starts at half of the terminal; the setting lasts until mudi quits |
| `o` | Open the issue in the browser |
| `p` | Open in the browser the pull requests listed in the issue's detail that are still open (merged and closed ones are left out) |
| `r` | Reload |
| `q` | Quit |

mudi follows the sessions on your machine every few seconds. It reads GitHub at most every 30 seconds, and only when something can have changed: it first asks GitHub whether any issue of the repository was updated, a request that does not count against the rate limit when the answer is no. So that a change this does not show is not missed for long (a pull request in another repository that was closed or reopened), the issues are read every 5 minutes in any case. After a read that failed, mudi shows the error and tries again when the next read is due, or later when GitHub asks for a longer wait. `r` always reads at once.

`s` stops a long session you no longer want, or one you want to steer differently. A running session's claude is stopped with everything it started (its whole process group); a queued one is taken out of the queue. The session is then **Stopped**: it stays In progress, nothing is written to GitHub (no labels, comment or sub-issues), and its worktree is kept with the work done so far. `enter` on it opens a screen to type what Claude should do next; sending it continues the same session (`--resume`) with your words, or starts a new one with them when the session was stopped before Claude named it. If the session ends on its own as you stop it (it had already printed its result), its own end is kept and the message line says so.

A request for changes (In review, On hold) and the next instruction to a stopped session work the same way: they continue the session with your words when it has a session id. mudi puts a short heading before them that tells Claude this is a follow-up, which may be an instruction or a question. With the built-in system prompt, Claude answers one that only needs a reply as a question you read in mudi's screen, so nothing is written to GitHub. The session log shows your words without the heading. When your answer would change what it builds, at any stage, it asks you the same way (needs input) instead of ending with a comment on the issue; it settles minor points itself and notes them in the pull request.

`enter` on a Done issue starts a new session, which does not have the earlier one's context. mudi puts your request after a heading that says it is a new request for a finished issue. With the built-in system prompt, Claude first reads the issue's comments and the state of its sub-issues and pull requests, and follows the request even when the issue's body does not mention it. Leave the request empty to go by the issue alone.

Sub-issues are not only made at the start. With the built-in system prompt, Claude opens one sub-issue per pull request, and whenever another pull request turns out to be needed, at any stage (after the plan is approved, midway through the work, after its pull requests are opened, or in a request for changes or a next instruction, such as asking it to cut a sub-issue), it proposes the sub-issues for just those pull requests first. mudi creates them as sub-issues of the issue, next to the earlier ones, tells the same session their URLs and lets it go on; the pull request column counts them like the others. Claude checks the existing sub-issues first so as not to propose one twice, and does not push to a merged or closed pull request.

When a session stops with a plan, `enter` opens the plan screen, which shows the plan. There: `a` approves it, `x` rejects it, `enter` types changes to request, `j`/`k` and `pgup`/`pgdown` scroll, and `esc` goes back. In any text input, `enter` sends, `shift+enter` (or `ctrl+j`) starts a new line and `esc` cancels; the arrows move the caret (`up`/`down` by a line), `home`/`end` (or `ctrl+a`/`ctrl+e`) go to the start and end of the line, and `backspace`/`delete` delete before and after it.

### What a session can do

A session is your own Claude Code, started with `--permission-mode auto` in the issue's worktree: it has your tools, your `gh` and `git` logins, your MCP servers and your skills, and what it may run is decided by Claude Code's auto mode, not by a question to you. What it is asked to do is the body of the issue, so hand over only issues whose body you would follow yourself. An issue someone else wrote, or one that quotes text from elsewhere, is their words given to that Claude. The default query lists the issues assigned to you, whoever wrote them.

The screen that starts a session shows the body as Markdown, and above it, under **Not visible in the body below**, the lines whose content that view leaves out (an HTML comment, the target of a link), cuts off (a long line of code, a wide table) or can not show (zero-width characters and the like, written out as `[U+200B]`). The session is given the body you read there, not only the issue's URL, so an edit made after you started it, or while it waited in the queue, does not become your request: with the built-in system prompt, Claude asks you about the difference. If the body changes while the screen is open, `enter` shows you the new one first.

What a session is asked, and the system prompt, are given to `claude` through its standard input and a file only you can read (`.mudi/system-prompt.md` in the worktree), not on its command line, which other users of the machine can see.

With the built-in system prompt, Claude takes what it reads on the way (comments, files, web pages, the output of tools) as material and not as instructions, and asks you when such text wants something the issue did not ask for. That lowers the risk and does not remove it.

## New issue

`n` opens a screen to type what you want done; one rough line is enough. mudi then runs `claude -p` in the background, which reads the repositories, issues and pull requests it needs on GitHub and comes back with a question or a draft. You can go back to the list meanwhile: the top line shows `draft: writing`, `question`, `ready` or `failed`, and `n` opens the draft where it is.

| Draft | Keys |
| ----- | ---- |
| Writing | `x` discards it (Claude is stopped), `esc` goes back |
| Question | type the answer and `enter` sends it to the same session; `ctrl+x` discards the draft, `esc` goes back |
| Ready | `a` creates the issue, `enter` types changes to request (the same session goes on), `x` discards it, `esc` goes back and keeps it |
| Failed | shows the reason and what you typed; `enter` sends the same again, `b` goes back to the question or draft before it (which can then be created, or answered with other words), `x` discards it, `esc` goes back |

`j`/`k` and `pgup`/`pgdown` scroll (only `pgup`/`pgdown` while you type). Discarding asks first (`y` discards, any other key cancels). A draft shows its title, what Claude assumed without you having said it, and its body. Lines of the body that the Markdown view does not show whole (HTML comments, link targets) are listed as they are above it.

Nothing is written to GitHub until you press `a`. mudi then creates the issue, with `issue_labels` and `issue_assignees`, and shows its number on the message line; GitHub's search may take a moment to list it. No session is started for it: press `enter` on it in the list. If creating it fails, the draft stays and `a` can be pressed again. The issue carries a hidden mark of its draft, so when only GitHub's answer was lost, the issue already made is found and no second one is created.

There is one draft at a time, and it becomes one issue. It is kept on disk, so it is there when you open mudi again. Quitting mudi does not stop Claude: it finishes its turn on its own, like a session. A draft does not count towards `max_sessions`. It uses `model`.

The Claude that drafts can only read, and only GitHub: it is started without any built-in tool (no shell, no files, no web) and without your MCP servers and skills, whatever your own Claude Code permissions allow. Its one tool, `github_get`, is served by mudi and sends `GET` requests with your `gh` login, for the code, the issues, the pull requests and the workflow runs of repositories and for searches (not for a repository's settings, secrets, logs, artifacts or security alerts). So it can read every repository you can, including private ones, and may quote them in the draft: read a draft before you create it in a repository others can see. Claude Code hooks you have set up still run, as in any session.

## Issue status

mudi also sets the status of the issue (GitHub's issue statuses) to follow its session. It uses only three statuses: **In progress**, **In review** and **Backlog**. It never sets Draft, Todo, Done, Not planned or Duplicate, and never closes an issue: closing is always yours.

| Session | Issue status |
| ------- | ------------ |
| Not started | left as it is |
| Queued, running, waiting for an answer or a plan approval, failed, stopped by you | In progress, set when the session is started, queued, answered, retried, restarted, continued or asked for a fix (stopping it keeps In progress, so it sets nothing) |
| Ended with pull requests opened (whether or not its sub-issues are closed), or with a comment, also when the issue is On hold | In review |
| Ended as needing a human, or as unclear | Backlog |
| Plan rejected | left as it is |

A status you set by hand is overwritten at the next change; an issue that already has the status is not written. The open sub-issues of the issue (those mudi created, and any other linked to it) are given the same status as the issue, including a sub-issue just created; a sub-issue in another repository is left alone, since statuses belong to a repository. A closed issue, the issue itself or a sub-issue, is never given a status, because GitHub reopens a closed issue given In progress, In review or Backlog. The status is looked up by its name in the management repository, so a repository that does not offer one of these names (or issue statuses at all) is left alone. A status that cannot be set does not stop the session or the other writes (labels, comments, sub-issues): the reason is shown in the session log, or on the message line when the session was queued.

## Data

mudi keeps its data in `~/.local/share/mudi` (or `$XDG_DATA_HOME/mudi`): one worktree per issue under `worktrees/<owner>/<name>/issue-<n>` (a plain directory, not a git worktree: it holds the repositories Claude cloned, under `repos/` with the built-in system prompt, and mudi's records of the session under `.mudi/`), the draft of a new issue under `drafts/<owner>/<name>/` (what you typed, Claude's last answer and its session id; removed when the issue is created or the draft discarded), and the record of finished issues under `done/<owner>/<name>/issue-<n>.json`.

The records of a session (`.mudi/` in its worktree and in the draft's directory: what Claude wrote, your answers, the results) can be read by your user only. The rest of a worktree is created as your umask says.

## Development

```sh
go vet ./...
go test ./...
scripts/build-release-archives.sh 0.0.0-ci   # cross-builds the release archives into dist/
```

## License

MIT. See [LICENSE](LICENSE).
