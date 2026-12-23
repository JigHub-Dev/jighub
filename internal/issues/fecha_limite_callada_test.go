package issues

import (
	"testing"
	"time"
)

func TestQuietDue(t *testing.T) {
	now := time.Date(2026, 12, 22, 23, 30, 0, 0, time.UTC)
	for text, quiet := range map[string]bool{"2026-12-01": true, "2026-12-22": true, "2026-12-23": true, "2026-12-24": false, "2027-06-01": false, "": false} {
		due, err := ParseDue(text)
		if err != nil {
			t.Fatal(err)
		}
		if got := QuietDue(due, now); got.Valid != quiet {
			t.Errorf("QuietDue(%q) = %+v", text, got)
		}
	}
}
