package celdas

import (
	"context"
	"strings"
	"testing"
)

func TestMapasPorSuDibujo(t *testing.T) {
	if KindOf("a/m.GeoJSON") != "documento" || Drawing("m.topojson") != "topojson" || Drawing("p.stl") != "stl" || Drawing("x.md") != "" {
		t.Fatal("tipos")
	}
	res := Compare(context.Background(), "m.geojson", "m.geojson", []byte(`{"type":"Point","coordinates":[1,2]}`+"\n"), []byte(`{"type":"Point","coordinates":[3,4]}`))
	if res.Notebook == nil || len(res.Notebook.Cells) != 1 || !strings.HasPrefix(res.Notebook.Cells[0].SrcAfter, "```geojson\n{") || res.Notebook.Cells[0].SrcBefore == "" {
		t.Fatalf("%+v", res)
	}
	if res = Compare(context.Background(), "m.md", "m.geojson", []byte("# x"), []byte("{}")); res.Why == "" {
		t.Error("de markdown a mapa no se compara")
	}
}

func TestDocumentoRSTPorBloques(t *testing.T) {
	res := Compare(context.Background(), "a.rst", "a.rst", []byte("T\n=\n\nuno\n"), []byte("T\n=\n\ndos\n"))
	if res.Kind != "documento" || res.Notebook == nil || len(res.Notebook.Cells) == 0 {
		t.Fatalf("%+v", res)
	}
	for _, c := range res.Notebook.Cells {
		if strings.Contains(c.SrcAfter, "===") {
			t.Errorf("se compara lo convertido: %q", c.SrcAfter)
		}
	}
}
