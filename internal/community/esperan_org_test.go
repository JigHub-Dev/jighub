package community

import (
	"testing"
	"time"
)

func TestEsperanDeLaOrganizacion(t *testing.T) {
	at := func(day int) time.Time { return time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC) }
	list := []ProjectAwaiting{{Project: "a/b", Awaiting: Awaiting{Number: 1, Since: at(5)}}, {Project: "a/c", Awaiting: Awaiting{Number: 2, Since: at(1)}}}
	got, more := MergeAwaiting(list, false)
	if more || len(got) != 2 || got[0].Project != "a/c" {
		t.Fatalf("lo que más lleva primero: %+v", got)
	}
	long := make([]ProjectAwaiting, OrgAwaitingMax+1)
	if got, more = MergeAwaiting(long, false); !more || len(got) != OrgAwaitingMax {
		t.Fatalf("corta: %d %v", len(got), more)
	}
}
