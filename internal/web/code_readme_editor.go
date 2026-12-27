package web

import (
	"context"
	"embed"
	"strings"

	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Escribir un README (docs/README-RICOS.md, «Editor»): plantillas y bloques. La vista previa, que comparte con tablas,
// mapas y cuadernos, está en code_vista_previa.go.

//go:embed plantillas_readme/*.md
var readmeTemplateFS embed.FS

func readmeTemplate(id, name string) (string, bool) {
	for _, t := range vcodigo.ReadmeTemplates {
		if t.ID != id {
			continue
		}
		b, err := readmeTemplateFS.ReadFile("plantillas_readme/" + id + ".md")
		if err != nil {
			return "", false
		}
		return strings.ReplaceAll(string(b), "{{nombre}}", name), true
	}
	return "", false
}

// applyReadmeTemplate llena el formulario con una plantilla. Nunca pisa texto. Devuelve el problema, en español, o "".
func applyReadmeTemplate(f *editForm, id, name string) string {
	return applyReadmeTemplateIn(codigoEditarES, f, id, name)
}

// applyReadmeTemplateIn es applyReadmeTemplate con el problema en el idioma de ctx.
func applyReadmeTemplateIn(ctx context.Context, f *editForm, id, name string) string {
	text, ok := readmeTemplate(id, name)
	switch {
	case !ok:
		return textos.CodigoEditarPlantillaNo.T(ctx)
	case strings.TrimSpace(f.Content) != "":
		return textos.CodigoEditarPlantillaConTexto.T(ctx)
	}
	if f.Path == "" || strings.HasSuffix(f.Path, "/") {
		f.Path += "README.md"
	}
	if !vbase.IsMarkdown(f.Path) {
		return textos.CodigoEditarPlantillaSoloMd.T(ctx)
	}
	f.Content = text
	return ""
}
