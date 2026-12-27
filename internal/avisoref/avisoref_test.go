package avisoref

import "testing"

func TestOpen(t *testing.T) {
	const id = "0190a1b2-0000-7000-8000-000000000001"
	for link, want := range map[string][2]string{
		"https://jighub.example/o/p/issues/12#c-" + id: {"issue ver o/p 12", `get_issue project="o/p" number=12`},
		"/o/p/propuestas/3":                            {"propuesta ver o/p 3", `get_review project="o/p" proposal=3`},
		"/o/p/cambio/41?tronco=v1":                     {"cambio ver o/p @41 --tronco v1", `get_review project="o/p" change=41`},
		"/o/p/discusiones/7":                           {"discusion ver o/p 7", `get_discussion project="o/p" number=7`},
		"/o/p/comparar/v1@2..v1@3":                     {"cambio ver o/p @3 --tronco v1", `compare_changes project="o/p" from=2 to=3 trunk="v1"`},
		"/o/p/comparar/v1@2..v2@3":                     {"", ""},
		"/o/p/troncos?tronco=v1#incidente-5":           {"incidente ver o/p 5 --tronco v1", `incidents project="o/p" id=5 trunk="v1"`},
		"/o/p/troncos?tronco=v1":                       {"", ""},
		"/o/p/preguntas#p-" + id:                       {"pregunta ver o/p " + id, `get_answer project="o/p" id="` + id + `"`},
		"/o/p/aprobaciones":                            {"aprobaciones o/p", "waiting_for_me"},
		"/o/p/incidentes/5":                            {"incidente ver o/p 5", `incidents project="o/p" id=5`},
		"/o/p/verificacion":                            {"incidentes o/p", `incidents project="o/p"`},
		"/o/p/despliegues/" + id:                       {"despliegue ver o/p " + id, `get_deployment project="o/p" id="` + id + `"`},
		"/o/p/issues/importar":                         {"", ""},
		"/o/p/issues/1; rm -rf":                        {"", ""},
		"/o$(x)/p/issues/1":                            {"", ""},
		"/ajustes/agentes":                             {"", ""},
		"https://jighub.example/o/p/x":                 {"", ""},
	} {
		if command, call := Open(link); command != want[0] || call != want[1] {
			t.Errorf("%s: %q, %q", link, command, call)
		}
	}
}
