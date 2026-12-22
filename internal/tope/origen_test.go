package tope

import "testing"

func TestOriginKeyCountsOneLineAsOne(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.7":                "203.0.113.7",
		"::ffff:203.0.113.7":         "203.0.113.7",
		"2001:db8:1:2::1":            "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff:ffff:0:9": "2001:db8:1:2::/64",
		"2001:db8:1:3::1":            "2001:db8:1:3::/64",
		"fe80::1%eth0":               "fe80::/64",
		"u:0b6f":                     "u:0b6f",
		"2001:db8:1:2::/64":          "2001:db8:1:2::/64",
	} {
		if got := OriginKey(in); got != want {
			t.Errorf("OriginKey(%q) = %q, se esperaba %q", in, got, want)
		}
	}
}
