package mcpsrv

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// swarm_status dice de una vez en qué archivos está cada carpeta, quién avisó que va a tocar qué y qué está tomado de la cola.
func TestEnjambrePorMCPDiceQuienTocaQue(t *testing.T) {
	swarm := `{"tip":4,"status":"green","agents_working":1,
		"folders":[{"folder":"p-1","agent":"bot","state":"busy","task":"cobro","draft_files":9,"paths":["a.go","b.go"]}],
		"intents":[{"agent":"codex","path":"src/pagos","note":"cambio el cobro","expires_at":"2026-12-23T04:00:00Z"}]}`
	queue := `{"data":[{"number":4,"title":"Arreglar","agent":"codex","expires_at":"2026-12-23T12:00:00Z"},{"number":5,"title":"Libre"}]}`
	_, s := newWaitFake(map[string][]waitAnswer{"/swarm": oks(swarm), "/queue": oks(queue)})
	got, err := s.swarmStatus(context.Background(), swarmStatusInput{Project: "a/b"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"toca: a.go, b.go (y 7 más)", "Tomado de la cola (1):", "#4 · codex", "Avisaron que van a tocar (1", "src/pagos", "cambio el cobro"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en\n%s", want, got)
		}
	}
	if strings.Contains(got, "Libre") || strings.Contains(got, "list_queue") {
		t.Errorf("sobra:\n%s", got)
	}

	// Sin permiso para la cola no se anuncia un fallo; si la cola no contesta, sí.
	for status, dicho := range map[int]bool{http.StatusForbidden: false, http.StatusInternalServerError: true} {
		_, s = newWaitFake(map[string][]waitAnswer{"/swarm": oks(`{"tip":4,"status":"green"}`),
			"/queue": {{status: status, body: `{"error":{"code":"x","message":"no"}}`}}})
		got, err = s.swarmStatus(context.Background(), swarmStatusInput{Project: "a/b"})
		if err != nil || strings.Contains(got, "list_queue") != dicho {
			t.Errorf("cola %d: %v\n%s", status, err, got)
		}
	}
}
