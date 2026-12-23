package web

import (
	"embed"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"strings"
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

// applyReadmeTemplate llena el formulario con una plantilla. Nunca pisa texto. Devuelve el problema, o "".
func applyReadmeTemplate(f *editForm, id, name string) string {
	text, ok := readmeTemplate(id, name)
	switch {
	case !ok:
		return "Esa plantilla no existe."
	case strings.TrimSpace(f.Content) != "":
		return "El archivo ya tiene texto: bórralo si quieres partir de una plantilla."
	}
	if f.Path == "" || strings.HasSuffix(f.Path, "/") {
		f.Path += "README.md"
	}
	if !vbase.IsMarkdown(f.Path) {
		return "Las plantillas son para archivos .md: cambia la ruta."
	}
	f.Content = text
	return ""
}
