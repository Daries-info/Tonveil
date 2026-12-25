package auth

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestKeys(t *testing.T) {
	a, prefix, hash, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	b, _, _, _ := NewKey()
	if a == b || !strings.HasPrefix(a, prefix) || len(a) < 40 {
		t.Errorf("weak or wrong key: %q %q", a, prefix)
	}
	if !bytes.Equal(hash, HashKey(a)) || bytes.Equal(hash, HashKey(b)) {
		t.Error("hash does not identify the key")
	}
}

func TestPasswords(t *testing.T) {
	first, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	second, _ := HashPassword("correct horse")
	if first == second {
		t.Error("salt is missing")
	}
	if ok, err := VerifyPassword("correct horse", first); err != nil || !ok {
		t.Errorf("correct password rejected: %v", err)
	}
	if ok, _ := VerifyPassword("wrong", first); ok {
		t.Error("wrong password accepted")
	}
	if _, err := VerifyPassword("x", "not a hash"); err == nil {
		t.Error("broken hash accepted")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	limit := 2
	l := NewLimiter(func() (int, time.Duration) { return limit, time.Minute })
	l.now = func() time.Time { return now }

	l.Fail("192.0.2.1")
	if blocked, _ := l.Blocked("192.0.2.1"); blocked {
		t.Error("blocked too early")
	}
	l.Fail("192.0.2.1")
	if blocked, rest := l.Blocked("192.0.2.1"); !blocked || rest != time.Minute {
		t.Errorf("not blocked: %v %v", blocked, rest)
	}
	if blocked, _ := l.Blocked("192.0.2.2"); blocked {
		t.Error("another address is blocked")
	}
	limit = 3
	if blocked, _ := l.Blocked("192.0.2.1"); blocked {
		t.Error("a new limit must apply immediately")
	}
	limit = 2
	now = now.Add(time.Minute)
	if blocked, _ := l.Blocked("192.0.2.1"); blocked {
		t.Error("still blocked after the window")
	}

	l.Fail("2001:db8::1")
	l.Fail("2001:db8::2")
	if blocked, _ := l.Blocked("2001:db8::3"); !blocked {
		t.Error("IPv6 must be grouped by /64")
	}
}

func TestLimiterMemoryIsBounded(t *testing.T) {
	l := NewLimiter(func() (int, time.Duration) { return 1, time.Hour })
	for i := range maxTracked + 100 {
		l.Fail(time.Unix(int64(i), 0).String())
	}
	if len(l.entries) > maxTracked {
		t.Errorf("%d entries", len(l.entries))
	}
}
