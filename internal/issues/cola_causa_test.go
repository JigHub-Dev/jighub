package issues

import "testing"

// La clase sigue a la frase: sin frase no hay clase, y con varios motivos gana el mismo que dice Waiting.
func TestWaitingCauseFollowsWaiting(t *testing.T) {
	for _, c := range []struct {
		item QueueItem
		want string
	}{
		{QueueItem{MaxTries: 3}, ""},
		{QueueItem{Holder: "bot", Blocked: true, MaxTries: 3}, ""},
		{QueueItem{Changed: true, Blocked: true, MaxTries: 3}, CauseChanged},
		{QueueItem{Tries: 3, MaxTries: 3}, CauseExhausted},
		{QueueItem{Awaiting: true, MaxTries: 3}, CauseAwaitingTests},
		{QueueItem{Blocked: true, Asking: true, MaxTries: 3}, CauseBlocked},
		{QueueItem{Asking: true, MaxTries: 3}, CauseQuestion},
		{QueueItem{Others: "ana", MaxTries: 3}, CauseAssigned},
		{QueueItem{PartsQueued: true, MaxTries: 3}, CauseParts},
		{QueueItem{Paused: true, MaxTries: 3}, CauseQueuePaused},
		{QueueItem{PlanPaused: 7, MaxTries: 3}, CausePlanPaused},
		{QueueItem{Unmatched: "nadie sabe go", MaxTries: 3}, CauseUnmatched},
	} {
		if got := c.item.WaitingCause(); got != c.want {
			t.Errorf("%+v: %q, quería %q (%q)", c.item, got, c.want, c.item.Waiting())
		}
		if c.want != "" && CauseLabel(c.want) == c.want {
			t.Errorf("%s sin nombre", c.want)
		}
	}
}
