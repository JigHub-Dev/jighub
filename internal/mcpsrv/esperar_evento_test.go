package mcpsrv

import (
	"context"
	"strings"
	"testing"
)

// for=event salta lo que no se pidió, y «since» lleva el cursor de una llamada a la siguiente.
func TestEsperarEvento(t *testing.T) {
	f, s := newWaitFake(map[string][]waitAnswer{"/events": oks(
		`{"data":[],"next_cursor":"c1"}`,
		`{"data":[{"id":2,"type":"land.created","data":{}}],"next_cursor":"c2"}`,
		`{"data":[{"id":3,"type":"discussion.closed","data":{"number":4,"url":"https://h/a/b/discusiones/4"}}],"next_cursor":"c3"}`,
	)})
	waitSays(t, s, waitForInput{For: "event", Types: "discussion.*", MaxSeconds: 1}, "Todavía no: falta un evento discussion.*", "since=e:c1")
	got := waitSays(t, s, waitForInput{For: "event", Types: "discussion.*", Since: "e:c1"}, "Cumplido: hay 1 eventos", "discussion.closed", "since=e:c3")
	if strings.Contains(got, "land.created") {
		t.Fatalf("lo que no se pidió no sale: %s", got)
	}
	if len(f.asked) != 3 {
		t.Fatalf("pedidas: %v", f.asked)
	}
	for _, in := range []waitForInput{{For: "event", Types: "no.existe"}, {For: "event", Since: "c3"}} {
		in.Project = "a/b"
		if _, err := s.waitFor(context.Background(), in); err == nil {
			t.Fatalf("debía fallar: %+v", in)
		}
	}
}
