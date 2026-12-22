package run

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/larmic/fwcheck/internal/plan"
)

// clock is a fake time that moves on by step every time it is read.
type clock struct {
	t    time.Time
	step time.Duration
}

func (c *clock) now() time.Time { c.t = c.t.Add(c.step); return c.t }

func result(from, to string, status Status) Result {
	return Result{Test: plan.Test{From: from, To: to}, Port: Port{"tcp", 443}, Status: status}
}

func TestProgress(t *testing.T) {
	var out bytes.Buffer
	c := &clock{t: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC), step: time.Second}
	p := NewProgress(&out, 4, c.now)

	p.Done(result("IoT", "Home", Passed))
	if got := out.String(); !strings.HasPrefix(got, "\r[#####···············]  1/4  from IoT → Home tcp/443") ||
		!strings.HasSuffix(got, "0 failed  0:01\x1b[K") {
		t.Errorf("first line = %q", got)
	}

	out.Reset()
	p.Done(result("IoT", "a network with a name far too long for the line", Failed))
	if got := out.String(); !strings.Contains(got, "2/4  from IoT → a network with a name far to…  1 failed  0:02") {
		t.Errorf("second line = %q", got)
	}

	p.Clear()
	if !strings.HasSuffix(out.String(), "\r\x1b[K") {
		t.Errorf("Clear did not remove the line: %q", out.String())
	}
	out.Reset()
	p.Clear()
	if out.Len() != 0 {
		t.Errorf("a second Clear wrote %q", out.String())
	}
}

func TestProgressIsThrottled(t *testing.T) {
	var out bytes.Buffer
	c := &clock{t: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC), step: time.Millisecond}
	p := NewProgress(&out, 100, c.now)
	for range 99 {
		p.Done(result("IoT", "Home", Passed))
	}
	if n := strings.Count(out.String(), "\r"); n > 3 {
		t.Errorf("wrote the line %d times within 100 ms, want it throttled", n)
	}
	p.Done(result("IoT", "Home", Passed))
	if !strings.Contains(out.String(), "[####################]  100/100") {
		t.Errorf("the last test must always be shown: %q", out.String())
	}
}

func TestRunReportsEveryResult(t *testing.T) {
	s := desired()
	p := plan.Build(s)
	var mu sync.Mutex
	n := 0
	count := func(Result) { mu.Lock(); n++; mu.Unlock() }
	_, err := Run(t.Context(), &fakeSystem{}, s, p, Options{RandomPort: 30000, Parallel: 4, Timeout: time.Second, OnResult: count})
	if err != nil {
		t.Fatal(err)
	}
	if n != len(p.Tests) {
		t.Errorf("OnResult called %d times, want once per test (%d)", n, len(p.Tests))
	}
}
