package mcpsrv

import (
	"strings"
	"testing"
)

// Lo que pide red_projects, para la tabla de permisos_test.go.
func init() {
	herramientas["red_projects"] = herramientas["my_work"]
	h := herramientas["red_projects"]
	h.args = []map[string]any{{}, {"org": "a", "cursor": "c"}}
	herramientas["red_projects"] = h
}

func TestProyectosEnRojoPorMCP(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/user/red-projects": `{"data":[{"project":"zzorg/zzweb","red_since":"2026-12-20T08:30:00Z","tip":12,"green_tip":9}]}`,
	}, &seen)
	out, err := s.redProjects(ctx, redProjectsInput{Org: "a"})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"zzorg/zzweb", "desde 2026-12-20 08:30", "hasta @12", "verde @9"} {
		if !strings.Contains(out, w) {
			t.Errorf("falta %q en:\n%s", w, out)
		}
	}
	if fuera := sellado.ReplaceAllString(out, ""); strings.Contains(fuera, "zz") {
		t.Errorf("texto ajeno fuera de las marcas:\n%s", fuera)
	}
	if want := "GET /api/v1/user/red-projects?limit=30&org=a"; len(seen) != 1 || seen[0] != want {
		t.Errorf("pidió %v", seen)
	}
}
