package launch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/testgate"
)

const (
	draftQuestion = `{"type":"result","subtype":"success","is_error":false,"session_id":"s1","structured_output":{"status":"question","question":"A or B?"}}`
	draftReady    = `{"type":"result","subtype":"success","is_error":false,"session_id":"s1","structured_output":{"status":"draft","title":"the title","body":"the body","assumptions":["x"]}}`
)

// draftEnv is a Drafts with a fake GitHub and a fake claude that appends its
// arguments to log, waits for the gate when there is one, and prints out.
type draftEnv struct {
	t              *testing.T
	d              Drafts
	fake           *githubtest.Server
	bin, log, gate string
}

func newDraftEnv(t *testing.T) *draftEnv {
	t.Helper()
	stopRunners(t)
	fake := githubtest.New(t, "o/r")
	c, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	e := &draftEnv{t: t, fake: fake, bin: bin, log: filepath.Join(bin, "log"), gate: filepath.Join(bin, "gate"),
		d: Drafts{DataDir: worktree(t), Repo: config.Repo{Owner: "o", Name: "r"}, Exe: mudi(t), SystemPrompt: "sp", Model: "m", GitHub: c,
			Fields: config.IssueFields{Labels: []string{"todo"}}}}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return e
}

// claude sets what claude does from now on.
func (e *draftEnv) claude(out string, gated bool) {
	e.t.Helper()
	wait := ""
	if gated {
		wait = testgate.Wait(e.gate)
	}
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\nprintf 'arg %s\\n' \"$@\" >> '" + e.log + "'\n" + wait + "printf '%s\\n' '" + out + "'\n"
	if err := os.WriteFile(filepath.Join(e.bin, "claude"), []byte(script), 0o755); err != nil {
		e.t.Fatal(err)
	}
}

func (e *draftEnv) args() string {
	b, _ := os.ReadFile(e.log)
	return string(b)
}

func (e *draftEnv) wait(kind state.DraftKind) state.Draft {
	e.t.Helper()
	return e.until("kind "+strconv.Itoa(int(kind)), func(d state.Draft) bool { return d.Kind == kind })
}

// until polls the draft until ok says it is as wanted, under a deadline.
func (e *draftEnv) until(want string, ok func(state.Draft) bool) state.Draft {
	e.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		d := e.d.Load()
		if ok(d) {
			return d
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("draft = %+v, want %s", d, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *draftEnv) ok(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func TestDraftFromRequestToIssue(t *testing.T) {
	e := newDraftEnv(t)
	if d := e.d.Load(); d.Kind != state.DraftNone {
		t.Fatalf("draft = %+v before any", d)
	}
	e.claude(draftQuestion, true)
	e.ok(e.d.Begin("add a key\nplease"))
	if d := e.d.Load(); d.Kind != state.DraftWriting || d.Request != "add a key\nplease" {
		t.Errorf("while claude works: %+v", d)
	}
	if err := e.d.Begin("another"); !errors.Is(err, ErrDraftExists) {
		t.Errorf("a second draft: %v", err)
	}
	release(t, e.gate)
	if d := e.wait(state.DraftQuestion); d.Question != "A or B?" {
		t.Errorf("question = %q", d.Question)
	}
	if log := e.args(); !strings.Contains(log, "arg Draft one issue for the management repository https://github.com/o/r.\n\n"+DraftRequestHeading+"\nadd a key\nplease\n") || !strings.Contains(log, "arg --model\narg m\n") {
		t.Errorf("first call:\n%s", log)
	}

	e.claude(draftReady, false)
	e.ok(e.d.Answer("B"))
	e.wait(state.DraftReady)
	e.ok(e.d.Revise("shorter"))
	d := e.wait(state.DraftReady)
	if log := e.args(); !strings.Contains(log, "arg --resume\narg s1\narg stdin\narg B\n") || !strings.Contains(log, "arg --resume\narg s1\narg stdin\narg "+DraftReviseHeading+"\nshorter\n") {
		t.Errorf("calls:\n%s", log)
	}
	if err := e.d.Answer("late"); !errors.Is(err, ErrDraftChanged) {
		t.Errorf("an answer to a draft: %v", err)
	}
	if n := len(e.fake.Created()); n != 0 {
		t.Fatalf("%d issues before the user said so", n)
	}

	if _, err := e.d.Create(context.Background(), d.Title, "not what is there"); !errors.Is(err, ErrDraftChanged) {
		t.Errorf("creating a text that is not the draft's: %v", err)
	}
	n, err := e.d.Create(context.Background(), d.Title, d.Body)
	if err != nil || n != 1 {
		t.Fatalf("Create = %d, %v", n, err)
	}
	if got := e.fake.Created()[0]; got.Title != "the title" || !strings.HasPrefix(got.Body, "the body\n") {
		t.Errorf("issue = %+v", got)
	}
	if l, _ := e.fake.CreatedWith(1); len(l) != 1 || l[0] != "todo" {
		t.Errorf("labels = %q", l)
	}
	if d := e.d.Load(); d.Kind != state.DraftNone {
		t.Errorf("draft after its issue was created: %+v", d)
	}
	if _, err := e.d.Create(context.Background(), d.Title, d.Body); !errors.Is(err, ErrDraftChanged) || len(e.fake.Created()) != 1 {
		t.Errorf("a second create: %v, %d issues", err, len(e.fake.Created()))
	}
}

func TestDraftStaysWhenCreatingFailsAndIsNotCreatedTwice(t *testing.T) {
	e := newDraftEnv(t)
	e.claude(draftReady, false)
	e.ok(e.d.Begin("x"))
	d := e.wait(state.DraftReady)
	for _, c := range []struct {
		name  string
		next  func(method, suffix string, code int)
		wrote int
	}{{"refused", e.fake.FailNext, 0}, {"answer lost", e.fake.LoseNext, 1}} {
		c.next("POST", "/repos/o/r/issues", 502)
		if _, err := e.d.Create(context.Background(), d.Title, d.Body); err == nil {
			t.Fatalf("%s: no error", c.name)
		}
		if got := e.d.Load(); got.Kind != state.DraftReady || len(e.fake.Created()) != c.wrote {
			t.Fatalf("%s: draft = %+v, %d issues", c.name, got, len(e.fake.Created()))
		}
	}
	if n, err := e.d.Create(context.Background(), d.Title, d.Body); err != nil || n != 1 || len(e.fake.Created()) != 1 {
		t.Errorf("Create again = %d, %v with %d issues; want the first one", n, err, len(e.fake.Created()))
	}
}

func TestFailedDraftKeepsTheWordsAndRetriesThem(t *testing.T) {
	e := newDraftEnv(t)
	e.claude(`{"type":"result","subtype":"error","is_error":true,"session_id":"s1","result":"no credit"}`, false)
	e.ok(e.d.Begin("the request"))
	d := e.wait(state.DraftFailed)
	if d.Request != "the request" || !strings.Contains(d.Reason, "no credit") {
		t.Errorf("draft = %+v", d)
	}
	e.claude(draftReady, false)
	e.ok(e.d.Retry())
	e.wait(state.DraftReady)

	e.claude("broken", false)
	e.ok(e.d.Revise("shorter"))
	d = e.wait(state.DraftFailed)
	if d.Sent != "shorter" || d.Title != "the title" || d.Body != "the body" {
		t.Errorf("after a failed revision: %+v; want the words and the draft before", d)
	}
	e.claude(draftReady, false)
	e.ok(e.d.Retry())
	e.wait(state.DraftReady)
	if got := strings.Count(e.args(), "arg "+DraftReviseHeading+"\nshorter\n"); got != 2 {
		t.Errorf("the changes were sent %d times, want 2:\n%s", got, e.args())
	}
}

// A runner that died (a crash, a restart of the machine) leaves a record that
// says running, with a pid that may belong to another process by now.
func TestDraftWhoseRunnerDiedIsNotShownAsWriting(t *testing.T) {
	e := newDraftEnv(t)
	e.claude(draftReady, false)
	e.ok(e.d.Begin("x"))
	e.wait(state.DraftReady)
	// The draft is ready from the moment its runner saved the record, a little
	// before that runner ends. It has to be gone, like the runner of the story.
	e.until("its runner gone", func(state.Draft) bool { return !runner.DraftBusy(e.d.dir()) })
	e.ok(session.Save(e.d.dir(), mk(t)(session.NewRunning(os.Getpid(), "s1", session.OutputPath(e.d.dir())))))
	if d := e.d.Load(); d.Kind != state.DraftFailed || d.Reason == "" {
		t.Fatalf("draft = %+v, want a failed one", d)
	}
	e.ok(e.d.Retry())
	e.wait(state.DraftReady)
}

func TestDiscardStopsClaudeAndRemovesTheDraft(t *testing.T) {
	e := newDraftEnv(t)
	e.claude(draftReady, true)
	e.ok(e.d.Begin("x"))
	e.wait(state.DraftWriting)
	e.ok(e.d.Discard())
	if g := claudeGroups(e.bin); len(g) != 0 {
		t.Errorf("claude is still running: %v", g)
	}
	if d := e.d.Load(); d.Kind != state.DraftNone || runner.DraftBusy(e.d.dir()) {
		t.Errorf("draft = %+v", d)
	}
	if _, err := os.Stat(e.d.dir()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the directory is still there: %v", err)
	}
	e.ok(e.d.Discard()) // nothing to discard is fine

	// The next draft has nothing of the one before.
	e.claude(draftQuestion, false)
	e.ok(e.d.Begin("y"))
	if d := e.wait(state.DraftQuestion); d.Request != "y" || d.Title != "" {
		t.Errorf("next draft = %+v", d)
	}
}

func TestDraftThatCouldNotStartKeepsTheRequest(t *testing.T) {
	e := newDraftEnv(t)
	e.d.Exe = filepath.Join(e.bin, "missing")
	e.claude(draftReady, false)
	if err := e.d.Begin("x"); err == nil {
		t.Fatal("no error")
	}
	if d := e.d.Load(); d.Kind != state.DraftFailed || d.Request != "x" {
		t.Fatalf("draft = %+v", d)
	}
	e.d.Exe = mudi(t)
	e.ok(e.d.Retry())
	e.wait(state.DraftReady)
}

func TestBrokenDraftFilesCanBeDiscarded(t *testing.T) {
	e := newDraftEnv(t)
	e.ok(os.MkdirAll(e.d.dir(), 0o755))
	e.ok(os.WriteFile(e.d.requestPath(), []byte("{"), 0o600))
	if d := e.d.Load(); d.Kind != state.DraftFailed || d.Reason == "" {
		t.Errorf("draft = %+v", d)
	}
	e.ok(e.d.Discard())
	if d := e.d.Load(); d.Kind != state.DraftNone {
		t.Errorf("draft = %+v", d)
	}
}

func TestRestoreGoesBackToTheDraftBeforeAFailedChange(t *testing.T) {
	e := newDraftEnv(t)
	e.claude(draftReady, false)
	e.ok(e.d.Begin("x"))
	e.wait(state.DraftReady)
	if err := e.d.Restore(); !errors.Is(err, ErrDraftChanged) {
		t.Errorf("Restore of a draft that did not fail: %v", err)
	}
	e.claude("broken", false)
	e.ok(e.d.Revise("shorter"))
	e.wait(state.DraftFailed)
	e.ok(e.d.Restore())
	d := e.d.Load()
	if d.Kind != state.DraftReady || d.Title != "the title" || d.Sent != "shorter" || len(d.Assumptions) != 1 {
		t.Fatalf("draft = %+v", d)
	}
	if n, err := e.d.Create(context.Background(), d.Title, d.Body); err != nil || n != 1 {
		t.Errorf("Create = %d, %v", n, err)
	}
}

// A stopped run's record does not say what the user had sent.
func TestRetryOfAStoppedAnswerSendsTheAnswer(t *testing.T) {
	e := newDraftEnv(t)
	e.claude(draftQuestion, false)
	e.ok(e.d.Begin("x"))
	e.wait(state.DraftQuestion)
	e.claude(draftReady, true)
	e.ok(e.d.Answer("the answer"))
	e.ok(session.RequestStop(e.d.dir()))
	if d := e.wait(state.DraftFailed); d.Sent != "the answer" || d.Question != "A or B?" {
		t.Errorf("draft = %+v", d)
	}
	e.claude(draftReady, false)
	e.ok(e.d.Retry())
	if d := e.wait(state.DraftReady); d.Sent != "" {
		t.Errorf("draft = %+v", d)
	}
	if got := strings.Count(e.args(), "arg --resume\narg s1\narg stdin\narg the answer\n"); got == 0 {
		t.Errorf("the answer was not sent again:\n%s", e.args())
	}
}

// claude names a session before it can be continued.
func TestRetryOfTheFirstRequestStartsOver(t *testing.T) {
	e := newDraftEnv(t)
	e.claude(`{"type":"system","session_id":"s1"}`, false)
	e.ok(e.d.Begin("x"))
	e.wait(state.DraftFailed)
	e.claude(draftReady, false)
	e.ok(e.d.Retry())
	e.wait(state.DraftReady)
	if strings.Contains(e.args(), "--resume") {
		t.Errorf("the retry resumed:\n%s", e.args())
	}
}

const lostClaude = "#!/bin/sh\necho 'No conversation found with session ID: s1' >&2\nexit 1\n"

// lost is a draft whose request for a change failed because claude no longer
// has the conversation.
func (e *draftEnv) lost() {
	e.t.Helper()
	e.claude(draftReady, false)
	e.ok(e.d.Begin("add a key"))
	e.wait(state.DraftReady)
	if err := os.WriteFile(filepath.Join(e.bin, "claude"), []byte(lostClaude), 0o755); err != nil {
		e.t.Fatal(err)
	}
	e.ok(e.d.Revise("shorter"))
	e.wait(state.DraftFailed)
	if rec, _, err := session.Load(e.d.dir()); err != nil || rec.SessionID() != "" {
		e.t.Fatalf("record = %+v, %v; the test needs one without a session id", rec, err)
	}
}

func TestRetryOfALostConversationStartsOverWithTheDraftAndTheWords(t *testing.T) {
	e := newDraftEnv(t)
	e.lost()
	before := e.d.Load()
	e.claude(draftReady, false)
	n := len(e.args())
	e.ok(e.d.Retry())
	e.wait(state.DraftReady)
	log := e.args()[n:]
	if strings.Contains(log, "arg --resume") {
		t.Errorf("the retry resumed: %s", log)
	}
	for _, want := range []string{DraftRequestHeading + "\nadd a key\n", DraftBeforeHeading + "\nTitle: " + before.Title + "\n", DraftAnswerHeading + "\n" + DraftReviseHeading + "\nshorter\n"} {
		if !strings.Contains(log, want) {
			t.Errorf("the instruction lacks %q: %s", want, log)
		}
	}
}

func TestRestoreOfALostConversationGivesTheDraftBack(t *testing.T) {
	e := newDraftEnv(t)
	e.lost()
	before := e.d.Load()
	e.ok(e.d.Restore())
	if d := e.d.Load(); d.Kind != state.DraftReady || d.Title != before.Title || d.Body != before.Body || d.Sent != "shorter" {
		t.Errorf("draft = %+v", d)
	}
}
