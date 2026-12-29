package web

import (
	"strconv"
	"testing"
	"time"
)

func TestLimiterForgetsOnlyQuietKeys(t *testing.T) {
	t.Parallel()
	now := time.Now()
	l := newLimiter(func() time.Time { return now }, 1, 1)
	for i := range 1000 {
		if i == 600 {
			now = now.Add(time.Second) // the first 600 have their allowance back
		}
		l.allow(strconv.Itoa(i))
	}
	l.allow("one more")
	if got := len(l.keys); got != 401 {
		t.Errorf("%d keys are kept, want 401: the others are quiet", got)
	}
	if l.allow("999") {
		t.Error("a key got a new allowance too early")
	}
}
