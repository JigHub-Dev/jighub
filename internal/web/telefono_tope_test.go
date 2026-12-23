package web_test

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// Pasados los envíos de la hora, lo demás se junta; algo roto sale igual y se lleva lo retenido.
func TestTelefonoTopePorHora(t *testing.T) {
	e, f := phoneEnv(t)
	_, body := phoneBody(t, map[string][2]string{}, "a", false)
	e.register(t, body, http.StatusNoContent)
	ana := mustUser(t, e, "ana")
	p := phoneProject(t, e)
	approval := func(title string) {
		if _, err := e.q.InsertNotification(context.Background(), store.InsertNotificationParams{UserID: ana.ID, ProjectID: &p.ID,
			Kind: "aprobacion", Urgency: string(notify.Immediate), Subject: title, Title: title, Href: "/equipo/tel/" + title, Detail: []byte("{}")}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 8 {
		approval("a" + strconv.Itoa(i))
		if n := e.flush(t); n != 1 {
			t.Fatalf("envío %d: %d", i, n)
		}
	}
	approval("novena")
	if n := e.flush(t); n != 0 {
		t.Fatalf("pasado el tope no sale: %d", n)
	}
	phoneNotice(t, e, ana.ID, p.ID, "roto")
	if n := e.flush(t); n != 1 || len(f.sent) != 9 || !strings.Contains(f.sent[8], "2 avisos nuevos") {
		t.Fatalf("lo roto sale con lo retenido: %d %v", n, f.sent)
	}
}
