package md

import (
	"strings"
	"testing"
)

func TestFigura(t *testing.T) {
	out := Figure("geojson", "```geojson\n{\"type\":\"LineString\",\"coordinates\":[[0,0],[1,1]]}\n```")
	if !strings.HasPrefix(out, `<figure class="md-plano"><svg`) || !strings.Contains(out, "geo-linea") {
		t.Error(out)
	}
	if Figure("geojson", "```geojson\nno\n```") != "" || Figure("geojson", "sin vallas") != "" {
		t.Error("lo que no se dibuja sale vacío")
	}
}

func TestFiguraDeDiagrama(t *testing.T) {
	got := Figure("mermaid", "```mermaid\ngraph TD; A-->B\n```\n<script>\n```")
	if !strings.HasPrefix(got, `<figure class="diagrama">`) || strings.Contains(got, "<script>") || !strings.Contains(got, "A--&gt;B") {
		t.Error(got)
	}
}
