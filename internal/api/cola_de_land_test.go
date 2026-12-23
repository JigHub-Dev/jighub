package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

func colaDeLandJig(op string, _ map[string]any) (any, string) {
	if op != "queue" {
		return nil, "InvalidArgument"
	}
	return map[string]any{"project": "cerrado", "tip": 12,
		"running": map[string]any{"batch_id": 8, "elapsed_ms": 1500, "phase": "check", "members": []any{map[string]any{"agent": "otro", "task": "tarea en curso"}}},
		"waiting": []any{map[string]any{"agent": "bot", "folder": "bot-1", "task": "arreglar el login", "since_ms": 700000, "files": 3, "zones": []string{}}},
		"recent": []any{map[string]any{"batch_id": 7, "took_ms": 900, "size": 1, "txs": []int{}, "outcome": "conflict",
			"members": []any{map[string]any{"agent": "bot", "task": "tarea que chocó", "outcome": "conflict"}}}},
	}, ""
}

// La cola de land la leen los miembros (API y jh): puesto, lote en curso y por qué no entró cada uno. A quien no es miembro, no.
func TestColaDeLand(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, colaDeLandJig)
	token := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead)
	f.botEnCerrado(t, "contributor")

	code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/land-queue", token)
	if code != 200 {
		t.Fatalf("land-queue: %d %v", code, obj)
	}
	waiting, _ := obj["waiting"].([]any)
	if len(waiting) != 1 || waiting[0].(map[string]any)["position"] != float64(1) || waiting[0].(map[string]any)["stuck"] != true {
		t.Errorf("waiting: %v", obj["waiting"])
	}
	if st, _ := obj["stats"].(map[string]any); st["batches"] != float64(1) || st["with_clash"] != float64(1) || st["median_ms"] != float64(900) {
		t.Errorf("stats: %v", obj["stats"])
	}

	base := f.servidor(t)
	jh := jhDe(t, base, token)
	code, out := jh("cola-de-land", "acme/cerrado")
	if code != 0 {
		t.Fatalf("jh cola-de-land: %d %s", code, out)
	}
	for _, want := range []string{"lote 8", "1. ", "arreglar el login", "tarea que chocó", "jig sync"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}

	if code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/land-queue?limit=99", token); code != 422 {
		t.Errorf("limit fuera de rango: %d %v", code, obj)
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("cola-de-land", "acme/cerrado"); code != 5 || strings.Contains(out, "login") {
		t.Errorf("con un agente de otro dueño: %d %s", code, out)
	}
	// Público: se ve el proyecto, pero la cola es de los miembros.
	if code, obj, _, _ := f.get("/api/v1/projects/acme/abierto/land-queue", ""); code != 401 {
		t.Errorf("anónimo en público: %d %v", code, obj)
	}
}
