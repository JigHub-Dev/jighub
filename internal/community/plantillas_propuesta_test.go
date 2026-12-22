package community

import (
	"fmt"
	"strings"
	"testing"
)

func rootOf(paths ...string) map[string]string {
	out := map[string]string{}
	for _, p := range paths {
		out[strings.ToLower(p)] = p
	}
	return out
}

func TestPlantillasDePropuesta(t *testing.T) {
	files := map[string]string{
		".jighub/PROPUESTA.md":                         "## Qué cambia\n",
		".jighub/PROPUESTA_TEMPLATE/fallo.md":          "---\nname: Arreglo de un fallo\nabout: Qué pasaba y cómo se probó\n---\n## Qué pasaba\n",
		".github/PULL_REQUEST_TEMPLATE/fallo.md":       "no se usa: gana la de jighub\n",
		".github/PULL_REQUEST_TEMPLATE/docs.md":        "## Qué páginas\n",
		".jighub/PROPUESTA_TEMPLATE/-.md":              "reservado\n",
		".jighub/PROPUESTA_TEMPLATE/sub/otra.md":       "en una subcarpeta\n",
		".jighub/PROPUESTA_TEMPLATE/notas.txt":         "no es markdown\n",
		".jighub/PROPUESTA_TEMPLATE/ilegible.md":       "",
		".jighub/PROPUESTA_TEMPLATE/predeterminada.md": "tapada por la de siempre\n",
	}
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	got := ProposalTemplates(rootOf(paths...), func(p string) (string, bool) { return files[p], files[p] != "" })
	var slugs []string
	for _, x := range got {
		slugs = append(slugs, x.Slug)
	}
	if s := strings.Join(slugs, ","); s != "predeterminada,fallo,docs" {
		t.Fatalf("plantillas: %s", s)
	}
	if f := got[1]; f.Name != "Arreglo de un fallo" || f.About != "Qué pasaba y cómo se probó" || f.Body != "## Qué pasaba\n" || f.Path != ".jighub/PROPUESTA_TEMPLATE/fallo.md" {
		t.Errorf("la del archivo de jighub: %+v", f)
	}
	if d := got[2]; d.Name != "docs" || d.Body != "## Qué páginas\n" {
		t.Errorf("sin encabezado el nombre es el del archivo: %+v", d)
	}
}

func TestPlantillasDePropuestaTienenTope(t *testing.T) {
	var paths []string
	for i := range MaxProposalTemplates + 5 {
		paths = append(paths, fmt.Sprintf(".jighub/PROPUESTA_TEMPLATE/p%02d.md", i))
	}
	reads := 0
	got := ProposalTemplates(rootOf(paths...), func(string) (string, bool) { reads++; return "x", true })
	if len(got) != MaxProposalTemplates || reads != MaxProposalTemplates {
		t.Errorf("tope de archivos: %d plantillas, %d lecturas", len(got), reads)
	}
	big := strings.Repeat("x", MaxProposalTemplateBytes)
	if got = ProposalTemplates(rootOf(paths...), func(string) (string, bool) { return big, true }); len(got) != maxProposalTemplatesSize/MaxProposalTemplateBytes {
		t.Errorf("tope de tamaño: %d", len(got))
	}
}
