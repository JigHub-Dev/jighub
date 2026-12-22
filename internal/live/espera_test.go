package live

import (
	"testing"
	"time"

	"jighub/internal/jigd"
)

func TestStreamWaitGrowsAndObeysRetryAfter(t *testing.T) {
	fails, last := 0, time.Duration(0)
	for range 4 {
		d := streamWait(&fails, nil)
		if d <= last {
			t.Fatalf("no crece: %v tras %v", d, last)
		}
		last = d
	}
	if d := streamWait(&fails, &jigd.Error{Code: "Busy", Limited: true, RetryAfter: 4 * time.Minute}); d < 4*time.Minute {
		t.Fatalf("no hace caso a Retry-After: %v", d)
	}
}
