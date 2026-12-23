package api_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/authz"
)

func incidentesJig(op string, _ map[string]any) (any, string) {
	if op != "verify_status" {
		return nil, "InvalidArgument"
	}
	return map[string]any{"enabled": true, "mode": "manual", "tip": 12,
		"incident": map[string]any{"id": 3, "reason": "tests", "opened_ms": 1797865682778, "green": 10, "summary": "falla el login", "suspects": []int{11, 12}, "tests": []string{"TestLogin"}},
		"history":  []any{map[string]any{"id": 2, "reason": "tests", "opened_ms": 1797000000000, "closed_ms": 1797000600000, "closed_by": 9, "summary": "falla el pago"}},
	}, ""
}

// jh incidentes, incidente ver, tomar y nota: un agente hace con ellos lo que alcanza su token; sin project.land solo lee, y el
// de otro dueño no ve nada.
func TestJhIncidentes(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, incidentesJig)
	f.botEnCerrado(t, "contributor")
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	pide := func(salida int, args []string, tiene ...string) {
		t.Helper()
		code, out := jh(args...)
		if code != salida {
			t.Fatalf("%v: %d %s", args, code, out)
		}
		for _, want := range tiene {
			if !strings.Contains(out, want) {
				t.Errorf("%v: falta %q en:\n%s", args, want, out)
			}
		}
	}
	pide(0, []string{"incidentes", "acme/cerrado"}, "#3  ABIERTO", "sin dueño", "#2  cerrado")
	pide(0, []string{"incidente", "tomar", "acme/cerrado", "3"}, "lo tiene @claude-ana")
	pide(0, []string{"incidente", "tomar", "acme/cerrado", "3"}, "lo tiene @claude-ana")
	pide(6, []string{"incidente", "tomar", "acme/cerrado", "2"}, "cerrado")
	pide(0, []string{"incidente", "nota", "acme/cerrado", "3", "--texto", "Era la migración."}, "Nota guardada")
	pide(5, []string{"incidente", "nota", "acme/cerrado", "99", "--texto", "x"})
	pide(0, []string{"incidente", "ver", "acme/cerrado", "3"}, "falla el login", "TestLogin", "@11 @12", "lo tiene @claude-ana", "Era la migración.", "Nota de @claude-ana", "No se cierra a mano desde aquí")
	pide(0, []string{"incidente", "ver", "acme/cerrado", "2"}, "Lo cerró @9.", "falla el pago")

	// Otro no lo toma mientras hay señales; pasado el plazo lo releva, y quien lo tiene (o una persona que gestione) lo suelta.
	humano := jhDe(t, base, f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	if code, out := humano("incidente", "tomar", "acme/cerrado", "3"); code != 6 || !strings.Contains(out, "ya lo tiene @claude-ana") {
		t.Errorf("tomar lo ajeno vivo: %d %s", code, out)
	}
	if _, err := f.pool.Exec(context.Background(), "UPDATE incident_owners SET renewed_at = now() - interval '1 hour'"); err != nil {
		t.Fatal(err)
	}
	pide(0, []string{"incidentes", "acme/cerrado"}, "se puede relevar")
	if code, out := humano("incidente", "tomar", "acme/cerrado", "3"); code != 0 || !strings.Contains(out, "Relevas a @claude-ana") {
		t.Errorf("relevo: %d %s", code, out)
	}
	pide(4, []string{"incidente", "soltar", "acme/cerrado", "3"}, "Lo tiene @ana")
	if code, out := humano("incidente", "soltar", "acme/cerrado", "3"); code != 0 {
		t.Errorf("soltar lo propio: %d %s", code, out)
	}
	pide(5, []string{"incidente", "soltar", "acme/cerrado", "3"}, "no lo tiene nadie")
	pide(0, []string{"incidente", "tomar", "acme/cerrado", "3", "--agente", "uno"}, "lo tiene @claude-ana")
	pide(6, []string{"incidente", "tomar", "acme/cerrado", "3", "--agente", "dos"}, "agente uno")

	var n int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_events WHERE action IN ('incident.claim', 'incident.note') AND actor_id = $1", f.bot.ID).Scan(&n); err != nil || n != 4 {
		t.Errorf("auditoría del agente: %d %v", n, err)
	}

	lector := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))
	if code, out := lector("incidentes", "acme/cerrado"); code != 0 {
		t.Errorf("leer sin project.land: %d %s", code, out)
	}
	for _, args := range [][]string{{"incidente", "tomar", "acme/cerrado", "3"}, {"incidente", "nota", "acme/cerrado", "3", "--texto", "no"}} {
		if code, out := lector(args...); code != 4 {
			t.Errorf("%v sin project.land: %d %s", args, code, out)
		}
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	for _, args := range [][]string{{"incidentes", "acme/cerrado"}, {"incidente", "ver", "acme/cerrado", "3"},
		{"incidente", "tomar", "acme/cerrado", "3"}, {"incidente", "nota", "acme/cerrado", "3", "--texto", "no"}} {
		if code, out := ajeno(args...); code != 5 || strings.Contains(out, "login") || strings.Contains(out, "migración") {
			t.Errorf("%v con un agente de otro dueño: %d %s", args, code, out)
		}
	}
}

// Con --tronco, los de ese tronco: se piden a jig con él, y su dueño y sus notas van aparte de los del mismo número en principal.
func TestJhIncidentesDeUnTroncoDeVersion(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		out, code := incidentesJig(op, args)
		if args["trunk"] == "v1" && code == "" {
			out.(map[string]any)["incident"].(map[string]any)["summary"] = "falla en la versión"
		}
		return out, code
	})
	f.botEnCerrado(t, "contributor")
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	humano := jhDe(t, base, f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	pide := func(quien func(...string) (int, string), salida int, args []string, tiene, sin []string) {
		t.Helper()
		code, out := quien(args...)
		if code != salida {
			t.Fatalf("%v: %d %s", args, code, out)
		}
		for _, want := range tiene {
			if !strings.Contains(out, want) {
				t.Errorf("%v: falta %q en:\n%s", args, want, out)
			}
		}
		for _, no := range sin {
			if strings.Contains(out, no) {
				t.Errorf("%v: sobra %q en:\n%s", args, no, out)
			}
		}
	}
	pide(jh, 0, []string{"incidente", "tomar", "acme/cerrado", "3"}, []string{"lo tiene @claude-ana"}, nil)
	pide(jh, 0, []string{"incidente", "nota", "acme/cerrado", "3", "--texto", "De principal."}, []string{"Nota guardada"}, nil)

	// El de la versión no hereda nada del de principal.
	pide(jh, 0, []string{"incidentes", "acme/cerrado", "--tronco", "v1"}, []string{"del tronco v1", "sin dueño"}, []string{"lo tiene"})
	pide(jh, 0, []string{"incidente", "ver", "acme/cerrado", "3", "--tronco", "v1"}, []string{"falla en la versión", "sin dueño"}, []string{"lo tiene", "De principal."})

	// Cada uno toma el suyo.
	pide(humano, 0, []string{"incidente", "tomar", "acme/cerrado", "3", "--tronco", "v1"}, []string{"lo tiene @ana"}, []string{"Relevas"})
	pide(jh, 6, []string{"incidente", "tomar", "acme/cerrado", "3", "--tronco", "v1"}, []string{"ya lo tiene @ana"}, nil)
	pide(jh, 0, []string{"incidente", "nota", "acme/cerrado", "3", "--tronco", "v1", "--texto", "De la versión."}, []string{"Nota guardada"}, nil)
	pide(jh, 0, []string{"incidente", "ver", "acme/cerrado", "3", "--tronco", "v1"}, []string{"lo tiene @ana", "De la versión."}, []string{"De principal."})
	pide(jh, 0, []string{"incidente", "ver", "acme/cerrado", "3"}, []string{"lo tiene @claude-ana", "De principal."}, []string{"De la versión."})
	pide(jh, 0, []string{"incidentes", "acme/cerrado"}, []string{"notas: 1"}, []string{"notas: 2", "del tronco"})
	pide(jh, 0, []string{"incidente", "informe", "acme/cerrado", "3", "--tronco", "v1"}, []string{"Es del tronco v1", "De la versión.", "Lo tomó: @ana"}, []string{"De principal."})

	// La nota de un tronco de versión, que no tiene página, la borra la persona que la escribió; un agente no.
	pide(humano, 0, []string{"incidente", "nota", "acme/cerrado", "3", "--tronco", "v1", "--texto", "Sobra."}, []string{"Nota guardada"}, nil)
	var note int64
	if err := f.pool.QueryRow(context.Background(), "SELECT id FROM incident_notes WHERE body = 'Sobra.'").Scan(&note); err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(note, 10)
	pide(jh, 4, []string{"incidente", "borrar-nota", "acme/cerrado", "3", id, "--tronco", "v1"}, nil, nil)
	pide(humano, 5, []string{"incidente", "borrar-nota", "acme/cerrado", "3", id}, nil, nil)
	pide(humano, 0, []string{"incidente", "borrar-nota", "acme/cerrado", "3", id, "--tronco", "v1"}, []string{"borrada"}, nil)
	pide(humano, 0, []string{"incidente", "ver", "acme/cerrado", "3", "--tronco", "v1"}, []string{"De la versión."}, []string{"Sobra."})

	// Soltar el de la versión deja el de principal como estaba.
	pide(jh, 4, []string{"incidente", "soltar", "acme/cerrado", "3", "--tronco", "v1"}, []string{"Lo tiene @ana"}, nil)
	pide(humano, 0, []string{"incidente", "soltar", "acme/cerrado", "3", "--tronco", "v1"}, nil, nil)
	pide(jh, 0, []string{"incidente", "ver", "acme/cerrado", "3"}, []string{"lo tiene @claude-ana"}, nil)

	lector := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))
	for _, args := range [][]string{{"incidente", "tomar", "acme/cerrado", "3", "--tronco", "v1"}, {"incidente", "nota", "acme/cerrado", "3", "--tronco", "v1", "--texto", "no"}} {
		pide(lector, 4, args, nil, nil)
	}
}
