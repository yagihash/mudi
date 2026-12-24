package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/sessionlog"
	"github.com/yagihash/mudi/internal/state"
)

// logAt is the clock of the screens below, so the line above the log does
// not change with the time of the run.
var logAt = time.Date(2026, 1, 2, 15, 4, 0, 0, time.UTC)

// logScreen is the screen of issues at w x h; the log of each is read from
// logs by its number.
func logScreen(issues []state.Issue, logs map[int][]sessionlog.Entry, w, h int) Model {
	m := New(listOf(issues, nil), Options{
		MaxSessions: 3,
		Now:         func() time.Time { return logAt },
		Log:         func(is state.Issue) ([]sessionlog.Entry, error) { return logs[is.Number], nil },
	})
	return sized(settleModel(m, m.Init()), w, h)
}

// rightSide is the lines of the right side of the screen, without colors and
// without the spaces at their end.
func rightSide(m Model) []string {
	var out []string
	for _, l := range strings.Split(strip(m.render()), "\n") {
		if _, r, ok := strings.Cut(l, " │ "); ok {
			out = append(out, strings.TrimRight(r, " "))
		}
	}
	return out
}

// mixedLog is a log of n entries that take one line or several, whatever the
// width: paths, long words, wide characters, and an entry without text or time.
func mixedLog(n int) []sessionlog.Entry {
	out := make([]sessionlog.Entry, n)
	for i := range out {
		e := sessionlog.Entry{At: logAt.Add(time.Duration(i) * time.Second), Kind: sessionlog.Read, Text: fmt.Sprintf("/x/file%d.go", i)}
		switch i % 5 {
		case 1:
			e.Kind, e.Text = sessionlog.Think, strings.TrimSpace(strings.Repeat(fmt.Sprintf("thought %d ", i), 3+i%9))
		case 2:
			e.Kind, e.Text = sessionlog.Run, strings.Repeat("x", 30+7*(i%11))
		case 3:
			e.Kind, e.Text = sessionlog.Think, strings.Repeat("記録を読む。", 1+i%7)
		case 4:
			e.At, e.Kind, e.Text = time.Time{}, sessionlog.Edit, ""
		}
		out[i] = e
	}
	return out
}

// The log is laid out from its newest entry back, and no further than the
// room goes. It shows what laying out every entry and keeping the last lines
// shows, at any width and in any room; an entry that fits only in part keeps
// its last lines.
func TestLogViewIsTheEndOfTheWholeLog(t *testing.T) {
	is := state.Issue{Number: 1, Title: "t", Session: state.Running()}
	status := paint(toneMuted, sessionlog.Status(is.Session, logAt, logAt))
	for _, n := range []int{0, 1, 2, 7, 40} {
		log := mixedLog(n)
		m := logScreen([]state.Issue{is}, map[int][]sessionlog.Entry{1: log}, 120, 30)
		for _, w := range []int{1, logPrefixWidth, logPrefixWidth + 1, 20, 33, 60, 200} {
			var whole []string
			for _, e := range log {
				whole = append(whole, entryLines(e, w)...)
			}
			if n == 0 {
				whole = []string{paint(toneMuted, "The session log is empty.")}
			}
			// Every small room, and the ones around the whole log.
			rooms := []int{-1}
			for r := 0; r <= min(len(whole)+3, 45); r++ {
				rooms = append(rooms, r)
			}
			for r := max(len(whole)-1, 46); r <= len(whole)+3; r++ {
				rooms = append(rooms, r)
			}
			for _, room := range rooms {
				var want []string
				if room >= 1 {
					want = append([]string{status}, whole[max(len(whole)-(room-1), 0):]...)
				}
				got := m.logView(is, w, room)
				if len(got) != len(want) || strings.Join(got, "\n") != strings.Join(want, "\n") {
					t.Fatalf("%d entries at width %d in a room of %d lines:\n%q\nwant\n%q", n, w, room, got, want)
				}
			}
		}
	}
}

// The screen is drawn again for every key and every read, and a log grows for
// as long as its session lives. So a frame does not cost more for a longer
// log: two logs that end in the same entries take the same work to draw. This
// takes no clock. It counts the allocations of a frame, of which the layout of
// each entry makes dozens: laying out all of the longer log makes over a
// hundred times those of the shorter one.
func TestAFrameDoesNotCostMoreForALongerLog(t *testing.T) {
	is := state.Issue{Number: 1, Title: "t", Session: state.Running()}
	end := mixedLog(100)
	frame := func(before int) (allocs float64, shown string) {
		log := append(mixedLog(before), end...)
		m := logScreen([]state.Issue{is}, map[int][]sessionlog.Entry{1: log}, 160, 50)
		return testing.AllocsPerRun(3, func() { m.View() }), strings.Join(rightSide(m), "\n")
	}
	short, shortShown := frame(0)
	long, longShown := frame(20000)
	if shortShown != longShown || !strings.Contains(shortShown, "/x/file95.go") {
		t.Fatalf("the two logs do not show the same end:\n%s\n\n%s", shortShown, longShown)
	}
	if long > 2*short {
		t.Errorf("a frame makes %v allocations for a log of 100 entries, and %v for one of 20100 that ends in the same", short, long)
	}
}

// What the right side shows follows the log, the width and the cursor: a log
// that grew shows its new end, another width wraps the same entries again,
// and another issue shows its own log.
func TestLogFollowsItsGrowthTheWidthAndTheCursor(t *testing.T) {
	issues := []state.Issue{
		{Number: 1, Title: "one", Session: state.Running()},
		{Number: 2, Title: "two", Session: state.Running()},
	}
	entry := func(text string) sessionlog.Entry {
		return sessionlog.Entry{At: logAt, Kind: sessionlog.Run, Text: text}
	}
	logs := map[int][]sessionlog.Entry{2: {entry("only of two")}}
	for i := range 30 {
		logs[1] = append(logs[1], entry(fmt.Sprintf("step %d of one", i)))
	}
	const h = 14
	// right is the right side, which fills the screen between its top line
	// and its last two.
	right := func(m Model) []string {
		t.Helper()
		r := rightSide(m)
		if len(r) != h-chromeLines {
			t.Fatalf("the right side is %d lines, want %d:\n%s", len(r), h-chromeLines, strings.Join(r, "\n"))
		}
		return r
	}
	m := logScreen(issues, logs, 240, h)
	r := right(m)
	if !strings.HasSuffix(r[len(r)-1], "run   step 29 of one") || !strings.HasSuffix(r[len(r)-2], "run   step 28 of one") {
		t.Fatalf("the log does not end in its newest entries:\n%s", strings.Join(r, "\n"))
	}

	// The log grows: the next read shows its new end.
	const long = "a command that is long enough to take two lines when the pane is narrow"
	logs[1] = append(logs[1], entry("step 30 of one"), entry(long))
	m, cmd := press(m, "r")
	m = settleModel(m, cmd)
	r = right(m)
	if !strings.HasSuffix(r[len(r)-1], "run   "+long) || !strings.HasSuffix(r[len(r)-2], "run   step 30 of one") {
		t.Fatalf("after the log grew it does not end in its new entries:\n%s", strings.Join(r, "\n"))
	}

	// A narrower terminal: the same entries, wrapped for the new width.
	m = sized(m, 120, h)
	r = right(m)
	n := len(r)
	if !strings.HasSuffix(r[n-3], "run   step 30 of one") ||
		!strings.Contains(r[n-2], "run   a command that is long enough") || strings.Contains(r[n-1], "run") ||
		strings.TrimSpace(strings.SplitN(r[n-2], "run", 2)[1])+" "+strings.TrimSpace(r[n-1]) != long {
		t.Fatalf("the newest entry is not wrapped onto the last two lines:\n%s", strings.Join(r, "\n"))
	}

	// Another issue: its own log, and nothing of the first one's. A log
	// shorter than the room starts under the line that says what the session
	// does.
	m, cmd = press(m, "j")
	m = settleModel(m, cmd)
	r = right(m)
	all := strings.Join(r, "\n")
	if !strings.Contains(all, "#2 two") || strings.Contains(all, "of one") ||
		!strings.HasSuffix(strings.TrimRight(all, "\n"), "Session running for less than a minute.\n15:04 run   only of two") {
		t.Errorf("the log of the other issue:\n%s", all)
	}
}
