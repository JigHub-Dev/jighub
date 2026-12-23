package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

// Comparar pide leer los dos lados: a quien le falta uno se le contesta como si no existiera, sin pedir nada a jig.
func TestCompararProyectosPermisosDeLosDosLados(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "cerrado", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: map[string]string{"a.go": "package a\n"}},
		{Agent: "ana", Motive: "suma", Task: "t2", Files: map[string]string{"a.go": "package a\n", "b.go": "package b\n"}},
	}})
	f.a.SetTools(api.Tools{JD: fj.Client})
	const abierto, cerrado = "/api/v1/projects/acme/abierto/comparison", "/api/v1/projects/acme/cerrado/comparison"
	for name, token := range map[string]string{
		"otra persona":         f.token(t, f.beto, f.beto, authz.ProjectRead),
		"agente sin concesión": f.token(t, f.bot, f.ana, authz.ProjectRead),
	} {
		var said []string
		for _, path := range []string{abierto + "?with=acme/cerrado", abierto + "?with=acme/no-existe", cerrado + "?with=acme/abierto"} {
			code, obj, _ := f.send("GET", path, token, "")
			if code != 404 {
				t.Errorf("%s en %s: %d %v", name, path, code, obj)
			}
			e, _ := obj["error"].(map[string]any)
			msg, _ := e["message"].(string)
			said = append(said, msg)
			if _, counted := obj["added"]; counted {
				t.Errorf("%s en %s: dio recuentos", name, path)
			}
		}
		if said[0] != said[1] {
			t.Errorf("%s distingue lo que no existe de lo que no puede leer: %q / %q", name, said[0], said[1])
		}
	}
	if code, _, _ := f.send("GET", cerrado+"?with=acme/abierto", "", ""); code != 401 {
		t.Errorf("sin token: %d", code)
	}
	if code, obj, _ := f.send("GET", abierto+"/review-summary?with=acme/cerrado", f.token(t, f.beto, f.beto, authz.ProjectRead), ""); code != 404 {
		t.Errorf("resumen sin poder leer: %d %v", code, obj)
	}
	if n := fj.Calls("log") + fj.Calls("tree") + fj.Calls("cat"); n != 0 {
		t.Fatalf("se pidió algo a jig sin permiso: %d llamadas", n)
	}

	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, obj, _ := f.send("GET", cerrado+"?with=acme/cerrado&with_at=1&at=2", ana, "")
	if code != 200 || obj["added"] != float64(1) || obj["removed"] != float64(0) || obj["changed"] != float64(0) {
		t.Fatalf("comparar: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", cerrado+"?with=acme/cerrado&with_at=1&at=2&path=b.go", ana, "")
	files, _ := obj["files"].([]any)
	if code != 200 || len(files) != 1 || !strings.Contains(files[0].(map[string]any)["diff"].(string), "+package b") {
		t.Fatalf("un archivo: %d %v", code, obj)
	}
	// Con menos contexto e ignorando espacios sigue saliendo el diff de lo que sí cambió.
	code, obj, _ = f.send("GET", cerrado+"?with=acme/cerrado&with_at=1&at=2&path=b.go&ignore_space=true&context=0", ana, "")
	files, _ = obj["files"].([]any)
	if code != 200 || len(files) != 1 || !strings.Contains(files[0].(map[string]any)["diff"].(string), "+package b") {
		t.Errorf("recortado: %d %v", code, obj)
	}
	if code, obj, _ = f.send("GET", cerrado+"?with=acme/cerrado&context=9", ana, ""); code != 400 {
		t.Errorf("context fuera de rango: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", cerrado+"/review-summary?with=acme/cerrado&with_at=1&at=2", ana, "")
	if code != 200 || obj["files_total"] != float64(1) || obj["from"] != float64(1) || obj["to"] != float64(2) || obj["with"] != "acme/cerrado" || obj["added"] != float64(1) {
		t.Errorf("resumen de la comparación: %d %v", code, obj)
	}
	if code, obj, _ = f.send("GET", cerrado, ana, ""); code != 400 {
		t.Errorf("sin with y sin original: %d %v", code, obj)
	}
}
