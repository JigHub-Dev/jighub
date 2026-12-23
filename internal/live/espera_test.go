package live

import (
	"testing"
	"time"

	"jighub/internal/jigd"
)

func TestStreamWaitGrowsAndObeysRetryAfter(t *testing.T) {
	w := &Watcher{}
	fails, last := 0, time.Duration(0)
	for range 4 {
		d := w.streamWait(&fails, nil)
		if d <= last {
			t.Fatalf("no crece: %v tras %v", d, last)
		}
		last = d
	}
	if d := w.streamWait(&fails, &jigd.Error{Code: "Busy", Limited: true, RetryAfter: 4 * time.Minute}); d < 4*time.Minute {
		t.Fatalf("no hace caso a Retry-After: %v", d)
	}
}
