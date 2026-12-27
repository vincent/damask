package mcp

import (
	"testing"
	"time"
)

func TestRateLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newRateLimiter(2, time.Minute, func() time.Time { return now })

	for i := range 2 {
		if okA, _ := l.allow("a"); !okA {
			t.Fatalf("request %d should pass", i+1)
		}
	}
	ok, retry := l.allow("a")
	if ok || retry < 1 || retry > 61 {
		t.Fatalf("third request: ok=%v retry=%d", ok, retry)
	}
	if okB, _ := l.allow("b"); !okB {
		t.Fatal("other keys have their own budget")
	}

	now = now.Add(61 * time.Second)
	if okA, _ := l.allow("a"); !okA {
		t.Fatal("budget should reset after the window")
	}
}
