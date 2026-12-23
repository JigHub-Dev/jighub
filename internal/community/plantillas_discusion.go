package community

import (
	"fmt"
	"slices"
	"strings"

	"jighub/internal/issues"
)

// Plantillas de discusión. Viven en el proyecto, como las de issue: un archivo `.jighub/DISCUSSION_TEMPLATE/<categoría>.md`,
// donde <categoría> es la dirección de la categoría (`preguntas`, `ideas`…). El encabezado `---` de las plantillas de issue se
// admite y no forma parte del texto. Como las de issue, un proyecto que no trae ninguna usa las del proyecto `perfil` de su
// organización.

// DiscussionTemplateDir es la carpeta, en minúsculas.
const DiscussionTemplateDir = ".jighub/discussion_template/"

// DiscussionTemplate es la plantilla de una categoría. Todo lo escribe quien mantiene el proyecto.
type DiscussionTemplate struct {
	Category string // dirección de la categoría: el nombre del archivo sin extensión, en minúsculas
	Path     string // ruta en el proyecto
	Body     string
	From     string // «org/perfil» si es heredada; Path es de ese proyecto
}

// HasDiscussionTemplates dice si la raíz trae algún archivo en la carpeta: entonces no se heredan.
func HasDiscussionTemplates(root map[string]string) bool {
	for path := range root {
		if strings.HasPrefix(path, DiscussionTemplateDir) {
			return true
		}
	}
	return false
}

// InheritedDiscussionTemplates son las del proyecto `perfil` (from) vistas desde un proyecto que no trae ninguna. No toca list.
func InheritedDiscussionTemplates(list []DiscussionTemplate, from string) []DiscussionTemplate {
	out := make([]DiscussionTemplate, len(list))
	for i, t := range list {
		t.From = from
		out[i] = t
	}
	return out
}

// DiscussionTemplates arma las plantillas de un proyecto con sus rutas (RootFiles), con los topes de las de issue. `read`
// devuelve false con lo que no se puede leer, no es texto o pasa de issues.MaxTemplateFile. Un archivo que no vale no sale y
// deja un aviso para quien mantiene el proyecto.
func DiscussionTemplates(root map[string]string, read func(path string) (string, bool)) ([]DiscussionTemplate, []issues.Warning) {
	var names []string
	for low := range root {
		if name, ok := strings.CutPrefix(low, DiscussionTemplateDir); ok && !strings.Contains(name, "/") && !strings.HasPrefix(name, ".") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var out []DiscussionTemplate
	var warnings []issues.Warning
	warn := func(path, problem string) {
		warnings = append(warnings, issues.Warning{Source: path, Problems: []string{problem}})
	}
	seen, size := 0, 0
	for _, name := range names {
		path := root[DiscussionTemplateDir+name]
		slug, isMD := strings.CutSuffix(name, ".md")
		if !isMD {
			if strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml") {
				warn(path, "las plantillas de discusión son archivos `.md`; los formularios `.yml` no se usan aquí")
			}
			continue
		}
		left := fmt.Sprintf("se leen como mucho %d archivos y %d KiB, por nombre: el resto no se ofrece", issues.MaxTemplateFiles, issues.MaxTemplateBytes>>10)
		if seen == issues.MaxTemplateFiles {
			warn(path, left)
			break
		}
		seen++
		text, ok := read(path)
		if !ok {
			warn(path, fmt.Sprintf("no se pudo leer: tiene que ser texto de %d KiB como mucho", issues.MaxTemplateFile>>10))
			continue
		}
		if size += len(text); size > issues.MaxTemplateBytes {
			warn(path, left)
			break
		}
		body := issues.ParseTemplate(slug, text).Body
		if strings.TrimSpace(body) == "" {
			continue
		}
		out = append(out, DiscussionTemplate{Category: slug, Path: path, Body: body})
	}
	return out, warnings
}
