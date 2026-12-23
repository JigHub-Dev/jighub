package web

import (
	"strings"
	"testing"

	"jighub/internal/deps"
)

// El dibujo no lleva nada activo y todo texto va escapado, venga de donde venga.
func TestDibujoDelMapa(t *testing.T) {
	if got := depsMapSVG(deps.Map{}); got != "" {
		t.Fatalf("sin relaciones: %q", got)
	}
	svg := depsMapSVG(deps.Map{Edges: []deps.MapEdge{{From: "app", To: "lib",
		Packages: []deps.MapUse{{Name: `</title><script>alert(1)</script>"`}}}}})
	for _, want := range []string{"<svg ", ">app</text>", ">lib</text>", "&lt;script&gt;"} {
		if !strings.Contains(svg, want) {
			t.Errorf("falta %q en %s", want, svg)
		}
	}
	for _, no := range []string{"<script", "<a ", "href=", "<foreignObject", "onload=", "<style"} {
		if strings.Contains(svg, no) {
			t.Errorf("sobra %q en %s", no, svg)
		}
	}
}
