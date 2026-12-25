package utils

import "testing"

func TestAddressBucket(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"2001:db8:1:2::1", "2001:db8:1:2:ffff::9", true},
		{"2001:db8:1:2::1", "2001:db8:1:3::1", false},
		{"192.0.2.1", "192.0.2.2", false},
		{"192.0.2.1", "::ffff:192.0.2.1", true},
	} {
		if got := AddressBucket(c.a) == AddressBucket(c.b); got != c.same {
			t.Errorf("%s and %s: same = %v", c.a, c.b, got)
		}
	}
}
