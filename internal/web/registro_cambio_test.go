package web_test

import (
	"net/http"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// salidaDeCorrida es lo que imprimió el código probado: con colores, HTML, secuencias de control y más de lo que se enseña.
var salidaDeCorrida = "PRINCIPIO-QUE-NO-SALE\n" + strings.Repeat("compilando un paquete\n", 800) +
	"\x1b[31m--- FAIL: TestCobro\x1b[0m\n<script>alert(\"registro\")</script>\n\x1b]0;titulo-de-terminal\x07campana\x07\n"

// conCorridaFallida hace que el jigd de juguete tenga la corrida 7, que juzgó al cambio pedido y falló.
func conCorridaFallida(verify map[string]any) {
	lastJigd.mu.Lock()
	defer lastJigd.mu.Unlock()
	rec := func(tx int) map[string]any {
		return map[string]any{"tx": tx, "parent": tx - 1, "agent": "ana", "kind": map[string]any{"type": "land"}, "files": 1, "folder": "f",
			"motive": "cambio del cobro", "task": "t", "links": 0, "has_notes": false, "time_unix_ms": 1797865682778}
	}
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		switch op {
		case "verify_status":
			if verify != nil {
				return verify, nil, true
			}
		case "log":
			if verify != nil { // tres entradas normales: sin reversión en el índice
				return map[string]any{"project": "jig", "tip": 3, "records": []any{rec(3), rec(2), rec(1)}}, nil, true
			}
		case "tests":
			return map[string]any{"project": "jig", "tx": args["tx"], "tip": 3, "position": "after_green", "failed_in": map[string]any{"run_id": 7, "tip": 3},
				"counts": map[string]any{"fail": 1, "flaky": 0}, "failures": []any{}}, nil, true
		case "runs":
			if args["output"] == true {
				return map[string]any{"project": "jig", "tip": 3, "kept": 1, "next_before": nil, "runs": []any{map[string]any{"run_id": 7, "scope": "full", "tip": 3,
					"started_ms": 1797865682000, "finished_ms": 1797865683000, "ok": false, "covers": map[string]any{"from": 2, "to": 3},
					"counts": map[string]any{"fail": 1, "flaky": 0}, "output": salidaDeCorrida}}}, nil, true
			}
		}
		return nil, nil, false
	}
}

// El registro de la corrida que falló sale en la página del cambio, en rojo o revertido, solo a los miembros (un lector con
// acceso cuenta). Ni a una visita ni a quien tiene cuenta y solo lee porque el proyecto es público.
func TestRegistroDeLaCorridaEnLaPaginaDelCambio(t *testing.T) {
	// Reversión automática apagada: jig abre un incidente con el culpable y no revierte nada.
	soloAvisa := map[string]any{"enabled": true, "mode": "manual", "tip": 3, "reverts": []any{}, "held": []any{},
		"incident": map[string]any{"id": 1, "reason": "auto_revert_off", "opened_ms": 1797865682778, "green": 1, "tip": 3, "suspects": []int{2},
			"tests": []string{"pkg::TestCobro"}, "responsible": map[string]any{"agent": "ana", "tx": 2, "motive": "cambio del cobro"}}}
	for _, c := range []struct {
		caso, estado string
		verify       map[string]any // nil: el de siempre, con @2 revertido en @3
	}{
		{"en rojo sin revertir", "en rojo", soloAvisa},
		{"revertido", "revertido en @3", nil},
	} {
		t.Run(c.caso, func(t *testing.T) {
			e := newEnv(t)
			conCorridaFallida(c.verify)
			e.login(t)
			e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
			const page = "/equipo/jig/cambio/2"
			const titulo = "Registro de la corrida que falló"

			ve := func(quien string) {
				t.Helper()
				b := expect(t, e.get(t, page), http.StatusOK, c.estado, titulo, "--- FAIL: TestCobro", "&lt;script&gt;alert(", "campana", "Falta el principio.")
				for _, no := range []string{"<script>alert", "\x1b", "\x07", "titulo-de-terminal", "PRINCIPIO-QUE-NO-SALE"} {
					if strings.Contains(b, no) {
						t.Errorf("%s: la página lleva %q", quien, no)
					}
				}
			}
			noVe := func(quien string) {
				t.Helper()
				b := expect(t, e.get(t, page), http.StatusOK, c.estado)
				for _, no := range []string{titulo, "TestCobro\n", "--- FAIL: TestCobro", "campana"} {
					if strings.Contains(b, no) {
						t.Errorf("%s ve %q del registro", quien, no)
					}
				}
			}

			ve("la dueña")
			e.cookie = nil
			noVe("una visita")
			e.sessionFor(t, e.addUser(t, "zoe", "", false).ID)
			noVe("una cuenta sin papel en el proyecto")
			lector := e.addUser(t, "leo", "", false)
			e.lectorDeJig(t, lector.ID)
			e.sessionFor(t, lector.ID)
			ve("un lector del proyecto")
		})
	}
}
