package api_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// jh tropiezos: un miembro los lee y marca los de su proyecto; sin project.settings no se marca, el que se da en un proyecto que
// no mantiene tampoco, y el agente de otro dueño no ve nada.
func TestJhTropiezos(t *testing.T) {
	f := setup(t)
	var mu sync.Mutex
	var marcados []string
	cut := func(id string, projects map[string]any, count int) map[string]any {
		return map[string]any{"id": id, "op": "land", "code": "Conflict", "message": "choca " + id, "count": count, "state": "abierto", "projects": projects,
			"examples": []any{
				map[string]any{"agent": "claude-ana", "message": "ejemplo de aquí", "project": "cerrado", "ms": 1797865682778},
				map[string]any{"agent": "ajeno", "message": "ejemplo de fuera", "project": "abierto", "ms": 1797865682778},
			}}
	}
	propio := cut("aqui", map[string]any{"cerrado": 2}, 2)
	compartido := cut("dos", map[string]any{"cerrado": 1, "abierto": 1}, 2)
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "cuts":
			all := []any{propio, compartido}
			switch args["id"] {
			case "aqui":
				all = []any{propio}
			case "dos":
				all = []any{compartido}
			}
			return map[string]any{"cuts": all, "total": len(all)}, ""
		case "cuts_resolve":
			mu.Lock()
			defer mu.Unlock()
			marcados = append(marcados, args["id"].(string))
			return map[string]any{}, ""
		}
		return nil, "InvalidArgument"
	})})
	f.botEnCerrado(t, "maintainer")
	base := f.servidor(t)
	perms := []authz.Action{authz.ProjectRead, authz.UserRead}

	sinPermiso := jhDe(t, base, f.token(t, f.bot, f.ana, perms...))
	code, out := sinPermiso("tropiezos", "acme/cerrado")
	if code != 0 || !strings.Contains(out, "ejemplo de aquí") || strings.Contains(out, "ejemplo de fuera") {
		t.Fatalf("tropiezos: %d %s", code, out)
	}
	if code, out := sinPermiso("tropiezo", "resolver", "acme/cerrado", "aqui", "--cambio", "@3"); code != 4 {
		t.Errorf("sin project.settings: %d %s", code, out)
	}

	jh := jhDe(t, base, f.token(t, f.bot, f.ana, append(perms, authz.ProjectSettings)...))
	if code, out := jh("tropiezo", "resolver", "acme/cerrado", "dos", "--cambio", "@3"); code != 4 {
		t.Errorf("se da en un proyecto que no mantiene: %d %s", code, out)
	}
	if code, out := jh("tropiezo", "resolver", "acme/cerrado", "aqui", "--cambio", "@3"); code != 0 || !strings.Contains(out, "resuelto en @3") {
		t.Errorf("resolver: %d %s", code, out)
	}

	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("tropiezos", "acme/cerrado"); code != 5 || strings.Contains(out, "ejemplo") {
		t.Errorf("leer con un agente de otro dueño: %d %s", code, out)
	}
	if code, out := ajeno("tropiezo", "resolver", "acme/cerrado", "aqui", "--cambio", "@3"); code != 5 {
		t.Errorf("resolver con un agente de otro dueño: %d %s", code, out)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(marcados) != 1 || marcados[0] != "aqui" {
		t.Errorf("marcados en jig: %v", marcados)
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), `select count(*) from audit_events where action = 'tropiezo.resolve' and result = 'ok'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("auditoría: %d %v", n, err)
	}
}
