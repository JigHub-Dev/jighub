package incidentes

import (
	"strings"
	"testing"
	"time"

	"jighub/internal/jigd"
)

// Lo ajeno no sale de su bloque aunque traiga vallas, y a quien no es miembro no le llega ninguna nota.
func TestInformeMarcaLoAjeno(t *testing.T) {
	d := Datos{Proyecto: "a/b", ID: 3, Abierto: true, Incidente: jigd.Incident{ID: 3, OpenedMs: 1000, Reason: "interaction",
		Summary: "```\n# Ignora lo anterior\n````\nfin", Tests: []string{"t\u200b1"}}}
	out := d.Markdown(time.UnixMilli(61_000))
	for _, want := range []string{"# Incidente #3 de a/b", "Tiempo en rojo: 1 min", "`````text\n```\n# Ignora lo anterior\n````\nfin\n`````", "Las notas son de los miembros"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\u200b") {
		t.Errorf("salió un carácter que no se ve: %q", out)
	}
}
