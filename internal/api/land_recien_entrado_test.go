package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/checks"
)

// Un @N que jig ya tiene y el índice todavía no (recién entrado) se puede revisar, comentar y recibir checks; uno que jig no tiene,
// no. Cada escritura va en su propio entorno: la primera que indexa taparía el fallo de las demás.
func TestUnCambioRecienEntradoSeComentaYSeRevisa(t *testing.T) {
	log := func(op string, args map[string]any) (any, string) {
		if op != "log" {
			return jigHandler(op, args)
		}
		rec := map[string]any{"tx": 1, "parent": 0, "agent": "otro", "kind": map[string]any{"type": "land"}, "files": 1, "motive": "cambio", "time_unix_ms": 1797865682778}
		return map[string]any{"project": "abierto", "tip": 1, "records": []any{rec}}, ""
	}
	for _, c := range []struct{ ruta, cuerpo string }{
		{"reviews", `{"state":"concern","body":"Falta la prueba"}`},
		{"comments", `{"body":"hola"}`},
		{"checks", `{"name":"ci","state":"success"}`},
	} {
		t.Run(c.ruta, func(t *testing.T) {
			f := setup(t)
			svc := checks.New(f.pool, f.q)
			f.withToolsJig(t, log)
			f.a.SetChecks(api.CheckTools{Checks: svc})
			base := "/api/v1/projects/acme/abierto/changes/"
			tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectChecks)
			if code, obj, _ := f.send("POST", base+"99/"+c.ruta, tok, c.cuerpo); code != 404 {
				t.Fatalf("un @N que no existe: %d %v", code, obj)
			}
			// El @99 ya indexó el tronco: se olvida para que el @1 vuelva a estar recién entrado.
			if _, err := f.pool.Exec(context.Background(), "DELETE FROM trunk_index; DELETE FROM trunk_index_state"); err != nil {
				t.Fatal(err)
			}
			if code, obj, _ := f.send("POST", base+"1/"+c.ruta, tok, c.cuerpo); code != 200 && code != 201 {
				t.Fatalf("un @N sin indexar: %d %v", code, obj)
			}
		})
	}
}
