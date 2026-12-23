package projectexport

import (
	"strings"
	"testing"

	"jighub/internal/store"
)

// Con jigd abierto por red, quien se va se lleva la historia desde su equipo; sin ella, la orden es la de la máquina de jigd.
func TestHistoriaPorRed(t *testing.T) {
	p := store.Project{Slug: "tienda", JigdProject: "ana.tienda"}
	remote := HistoryFrom(p, "https://jigd.ejemplo.com")
	for _, want := range []string{"jig login https://jigd.ejemplo.com\n", "jig --server https://jigd.ejemplo.com --project ana.tienda git export tienda-git"} {
		if !strings.Contains(remote.Command, want) {
			t.Errorf("falta %q en %q", want, remote.Command)
		}
	}
	if strings.Contains(remote.Command+remote.Where, "--include-private") || !strings.Contains(remote.Where, "En tu equipo") {
		t.Errorf("desde fuera: %+v", remote)
	}
	if local := HistoryFrom(p, ""); local != History(p) || local.Command != "jig git export --project ana.tienda tienda-git" {
		t.Errorf("sin red: %+v", local)
	}
}
