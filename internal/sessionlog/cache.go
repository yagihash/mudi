package sessionlog

import (
	"os"
	"slices"
	"sync"
	"time"

	"github.com/yagihash/mudi/internal/session"
)

// Cache is Load that keeps the log it read last: the screen asks for the log of
// the same session every few seconds, and the output of a long one is many
// megabytes. The zero value is ready.
type Cache struct {
	mu       sync.Mutex
	worktree string
	files    [4]fileState
	entries  []Entry
}

// fileState tells whether a file is the one that was read.
type fileState struct {
	size  int64
	mtime time.Time
}

// filesOf is the state of each file that Load reads.
func filesOf(worktree string) (out [4]fileState) {
	for i, p := range []string{session.OutputPath(worktree), session.TimesPath(worktree), session.AnswersPath(worktree), session.Path(worktree)} {
		if fi, err := os.Stat(p); err == nil {
			out[i] = fileState{fi.Size(), fi.ModTime()}
		}
	}
	return out
}

// Load is the package's Load, read again only when a file of it changed.
func (c *Cache) Load(worktree string) ([]Entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Looked at before the read, so what is written during it is read next time.
	files := filesOf(worktree)
	if c.worktree == worktree && c.files == files {
		return slices.Clone(c.entries), nil
	}
	entries, err := Load(worktree)
	if err != nil {
		c.worktree = ""
		return nil, err
	}
	c.worktree, c.files, c.entries = worktree, files, entries
	return slices.Clone(entries), nil
}
