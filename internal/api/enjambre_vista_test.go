package api_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// jigAtascado es un jigd falso con un poco de todo: una carpeta parada, otra sin latido, un choque, el tronco en rojo, un
// tropiezo, una aprobación pendiente y un cambio retenido sin revertir.
func jigAtascado(op string, args map[string]any) (any, string) {
	ago := func(d time.Duration) int64 { return time.Now().Add(-d).UnixMilli() }
	project, _ := args["project"].(string)
	switch op {
	case "ping":
		return map[string]any{"capabilities": []string{}}, ""
	case "folders":
		return map[string]any{"project": project, "tip": 9, "trunk": map[string]any{"tip": 9, "green": 8}, "folders": []any{
			map[string]any{"folder": project + "-1", "agent": "claude-ana", "state": "busy", "task": "arreglar el login", "base_tx": 8,
				"busy_since_ms": ago(3 * time.Hour), "last_photo_ms": ago(2 * time.Hour), "paths": []string{"src/login.go"}},
			map[string]any{"id": "p9", "agent": "codex-lejos", "task": "migrar datos", "base": 8, "paths": []string{},
				"since_ms": ago(4 * time.Hour), "seen_ms": ago(3 * time.Hour), "active_ms": ago(3 * time.Hour), "expired": true},
		}}, ""
	case "board":
		return map[string]any{"project": project, "now_ms": time.Now().UnixMilli(), "folders": []any{}, "approvals": map[string]any{}}, ""
	case "concerns": // los reparos, que el cliente pide junto con el tablero
		return map[string]any{"concerns": []any{}}, ""
	case "queue":
		return map[string]any{"project": project, "tip": 9, "waiting": []any{}, "recent": []any{
			map[string]any{"batch_id": 4, "started_ms": ago(10 * time.Minute), "took_ms": 1000, "outcome": "conflict", "members": []any{
				map[string]any{"agent": "claude-ana", "folder": project + "-1", "task": "arreglar el login", "outcome": "conflict"},
			}},
		}}, ""
	case "verify_status":
		return map[string]any{"enabled": true, "tip": 9,
			"incident": map[string]any{"id": 7, "opened_ms": ago(time.Hour), "summary": "falla TestLogin"},
			"held":     []any{map[string]any{"tx": 5, "agent": "claude-ana", "tests": []string{"TestPagos"}, "time_ms": ago(5 * time.Hour)}},
		}, ""
	case "approvals":
		return map[string]any{"approvals": []any{map[string]any{"id": "A1", "state": "pending", "agent": "claude-ana", "motive": "cambia el cobro",
			"created_unix_ms": ago(2 * time.Hour), "paths": []any{}, "reasons": []any{}}}}, ""
	case "trunks":
		return map[string]any{"project": project, "trunks": []any{}}, ""
	case "cuts":
		// c2 no le pasó a ningún agente con nombre: no sale como atascado.
		return map[string]any{"total": 2, "cuts": []any{map[string]any{"id": "c2", "op": "cat", "code": "NotFound", "message": "CODEOWNERS no existe en @N",
			"count": 2, "state": "abierto", "last_ms": ago(time.Minute), "projects": map[string]any{project: 2},
			"agents": []any{map[string]any{"agent": "?", "count": 2}}}, map[string]any{"id": "c1", "op": "start", "code": "Busy", "message": "no quedan carpetas",
			"count": 3, "state": "abierto", "last_ms": ago(time.Minute), "projects": map[string]any{project: 3},
			"examples": []any{map[string]any{"agent": "claude-ana", "project": project, "message": "x", "ms": ago(time.Minute)}}}}}, ""
	}
	return nil, "InvalidArgument"
}

// El enjambre de un vistazo por la API y por jh: un miembro ve lo atascado, lo que espera a una persona y quién trabaja en
// qué; quien no es miembro, solo el recuento; y en un proyecto privado, quien no tiene acceso no ve ni eso.
func TestSwarmAtAGlance(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, jigAtascado)
	f.withIssues()
	f.botEnCerrado(t, "contributor")
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"

	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.UserRead)
	if code, obj, _ := f.send("POST", priv+"/questions", bot, `{"question":"¿Borro la tabla?","blocked":true}`); code != 201 {
		t.Fatalf("preguntar: %d %v", code, obj)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead) // jh pide user.read para entrar
	code, obj, _ := f.send("GET", priv+"/swarm", ana, "")
	if code != 200 {
		t.Fatalf("miembro: %d %v", code, obj)
	}
	kinds := func(field string) []string {
		var out []string
		for _, x := range obj[field].([]any) {
			out = append(out, x.(map[string]any)["kind"].(string))
		}
		return out
	}
	stuck, waiting := kinds("stuck"), kinds("needs_person")
	for _, k := range []string{"red", "conflict", "stalled", "no_signal", "cut"} {
		if !slices.Contains(stuck, k) {
			t.Errorf("atascado: falta %s en %v", k, stuck)
		}
	}
	for _, x := range obj["stuck"].([]any) {
		if title, _ := x.(map[string]any)["title"].(string); strings.Contains(title, "CODEOWNERS") {
			t.Errorf("atascado: un tropiezo sin agente: %s", title)
		}
	}
	if len(stuck) == 0 || stuck[0] != "red" {
		t.Errorf("el rojo va primero: %v", stuck)
	}
	if !slices.Equal(waiting, []string{"held_change", "approval", "question"}) { // lo que más lleva esperando, primero
		t.Errorf("espera a una persona: %v", waiting)
	}
	for _, x := range obj["needs_person"].([]any) {
		m := x.(map[string]any)
		if url, _ := m["url"].(string); !strings.HasPrefix(url, "https://hub.example.com/acme/cerrado/") {
			t.Errorf("enlace: %v", m)
		}
	}
	for _, x := range obj["folders"].([]any) {
		m := x.(map[string]any)
		if m["since"] == nil || m["agent"] == "claude-ana" && m["stalled"] != true || m["agent"] == "codex-lejos" && m["no_signal"] != true {
			t.Errorf("carpeta: %v", m)
		}
	}
	if obj["incomplete"] != nil {
		t.Errorf("fuentes sin leer: %v", obj["incomplete"])
	}

	// En el público, sin ser miembro: el recuento y nada más.
	nora, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	fuera := f.token(t, nora, nora, authz.ProjectRead, authz.UserRead)
	for nombre, token := range map[string]string{"anónimo": "", "sin ser miembro": fuera} {
		code, obj, _ := f.send("GET", pub+"/swarm", token, "")
		if code != 200 || obj["agents_working"].(float64) != 1 {
			t.Fatalf("%s: %d %v", nombre, code, obj)
		}
		for _, k := range []string{"stuck", "needs_person", "folders"} {
			if n := len(obj[k].([]any)); n != 0 {
				t.Errorf("%s: %s = %d", nombre, k, n)
			}
		}
	}
	// En el privado, sin acceso: nada.
	if code, _, _ := f.send("GET", priv+"/swarm", fuera, ""); code != 404 {
		t.Errorf("privado sin acceso: %d", code)
	}

	base := f.servidor(t)
	jh := jhDe(t, base, ana)
	codigo, out := jh("enjambre", "acme/cerrado")
	if codigo != 0 {
		t.Fatalf("jh enjambre: %d %s", codigo, out)
	}
	for _, s := range []string{"Atascado (", "Tronco en rojo", "Choque", "Parado", "Sin latido", "Tropiezo", "Espera a una persona (3)", "Pregunta", "Aprobación", "Retenido", "Trabajando", "@claude-ana"} {
		if !strings.Contains(out, s) {
			t.Errorf("jh enjambre: falta %q en\n%s", s, out)
		}
	}
	if codigo, out := jhDe(t, base, fuera)("enjambre", "acme/abierto"); codigo != 0 || !strings.Contains(out, "de los miembros") || strings.Contains(out, "arreglar el login") {
		t.Errorf("jh sin ser miembro: %d %s", codigo, out)
	}
	if codigo, out := jhDe(t, base, f.otroAgente(t))("enjambre", "acme/cerrado"); codigo != 5 || strings.Contains(out, "arreglar el login") {
		t.Errorf("jh sin acceso: %d %s", codigo, out)
	}
}
