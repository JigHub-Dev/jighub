package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

// Las rutas de símbolos no dan más que leer el proyecto: un agente al que no se le concedió (aunque su responsable sí llegue),
// uno sin project.read y otra persona sin acceso reciben lo mismo que si no existiera.
func TestSimbolosSinAccesoAPI(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "cerrado", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1",
		Files: map[string]string{"a.go": "package a\n\nfunc Run() {}\n"}}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	for name, token := range map[string]string{
		"agente sin concesión":    f.token(t, f.bot, f.ana, authz.ProjectRead),
		"agente sin project.read": f.token(t, f.bot, f.ana, authz.UserRead),
		"otra persona":            f.token(t, f.beto, f.beto, authz.ProjectRead),
		"sin token":               "",
	} {
		for _, route := range []string{"symbols?q=Run", "symbols/outline?path=a.go", "symbols/definition?name=Run", "symbols/calls?name=Run", "symbols/source?path=a.go&name=Run"} {
			code, obj, _ := f.send("GET", "/api/v1/projects/acme/cerrado/"+route, token, "")
			e, _ := obj["error"].(map[string]any)
			msg, _ := e["message"].(string)
			if code != 404 || !strings.Contains(msg, "no tienes acceso") {
				t.Errorf("%s en %s: %d %v", name, route, code, obj)
			}
		}
	}
}
