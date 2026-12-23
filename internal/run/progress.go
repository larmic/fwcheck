package run

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Progress shows how far a run is on one line that keeps rewriting itself: a bar, the count, the
// test that just finished, the failures so far and the time. It is meant for a terminal only; in
// a log every rewrite would be a line of its own.
type Progress struct {
	w       io.Writer
	total   int
	now     func() time.Time
	start   time.Time
	mu      sync.Mutex
	done    int
	failed  int
	written time.Time // when the line was last written
	shown   bool      // whether a line is on the screen
}

// progressEvery limits how often the line is rewritten.
const progressEvery = 100 * time.Millisecond

// NewProgress starts the progress of a run of total tests.
func NewProgress(w io.Writer, total int, now func() time.Time) *Progress {
	return &Progress{w: w, total: total, now: now, start: now()}
}

// Done counts a finished test; safe to call from several goroutines.
func (p *Progress) Done(r Result) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.done++
	if r.Status == Failed {
		p.failed++
	}
	now := p.now()
	if p.done < p.total && now.Sub(p.written) < progressEvery {
		return
	}
	p.written = now
	p.shown = true
	_, _ = fmt.Fprintf(p.w, "\r%s\x1b[K", p.line(r, now)) // best effort: progress must never stop a run
}

// Clear removes the line, so the results start on a clean line.
func (p *Progress) Clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.shown {
		_, _ = fmt.Fprint(p.w, "\r\x1b[K")
		p.shown = false
	}
}

func (p *Progress) line(last Result, now time.Time) string {
	const width = 20
	filled := 0
	if p.total > 0 {
		filled = p.done * width / p.total
	}
	bar := strings.Repeat("#", filled) + strings.Repeat("·", width-filled)
	test := fmt.Sprintf("from %s → %s %s", last.From, last.Target(), last.Port)
	if utf8.RuneCountInString(test) > 40 {
		test = string([]rune(test)[:39]) + "…"
	}
	elapsed := now.Sub(p.start).Round(time.Second)
	return fmt.Sprintf("[%s]  %d/%d  %-40s  %d failed  %d:%02d",
		bar, p.done, p.total, test, p.failed, int(elapsed.Minutes()), int(elapsed.Seconds())%60)
}
