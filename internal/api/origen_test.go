package api

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/declarado"
	"jighub/internal/jigd"
)

// Lo declarado sale con tope y sin correos, `omitted` va aparte, y jh y el MCP lo dicen como declarado.
func TestDeclaredOriginView(t *testing.T) {
	passed, of := false, uint64(2)
	r := jigd.Record{Tx: 3, Kind: jigd.Kind{Type: "revert", Of: &of}, Omitted: []string{jigd.OmittedMotive, jigd.OmittedNotes},
		DeclaredOrigin: &jigd.DeclaredOrigin{ProjectID: "p", AgentTest: &passed, Green: "full",
			Check: &jigd.DeclaredCheck{Command: "make ana@example.com " + strings.Repeat("x", declaredCommandMax), DurationMs: 7},
			Zones: make([]jigd.DeclaredCheck, declaredZonesMax+1)}}
	j := changeJSON{Kind: "import"}
	j.declare(r)
	d := j.DeclaredOrigin
	if d == nil || j.State != stateDeclared || !j.Unpublished || j.Kind != "revert" || j.Reverts == nil || len(j.Omitted) != 2 ||
		len(d.Zones) != declaredZonesMax || strings.Contains(d.Check.Command, "ana@") || len([]rune(d.Check.Command)) > declaredCommandMax {
		t.Fatalf("declarado: %+v %+v", j, d)
	}
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	var o declarado.Campos
	if err := json.Unmarshal(b, &o); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"no comprobado aquí", "sin archivos publicados", "nota no publicada", "motivo no publicado"} {
		if !strings.Contains(o.Marcas(), want) {
			t.Errorf("falta %q en %q", want, o.Marcas())
		}
	}
	datos := strings.Join(o.Datos(), "\n")
	for _, want := range []string{"comprobación: make", "(7 ms)", "prueba del agente: no (falló)", "verde en el origen: completo"} {
		if !strings.Contains(datos, want) {
			t.Errorf("falta %q en %q", want, datos)
		}
	}
	own := changeJSON{Kind: "land"}
	own.declare(jigd.Record{Tx: 1})
	if own.State != "" || own.DeclaredOrigin != nil || own.Kind != "land" {
		t.Errorf("un cambio hecho aquí no es declarado: %+v", own)
	}
}
