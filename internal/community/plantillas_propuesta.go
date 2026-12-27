package community

import (
	"context"
	"sort"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/textos"
)

// Plantillas de propuesta. Viven en el proyecto, como las de issue: la de siempre (ProposalTemplateNames) y, además, las que
// tienen nombre, un archivo `.md` por plantilla en `.jighub/PROPUESTA_TEMPLATE/` (o el alias de GitHub), con el mismo encabezado
// que las de issue en markdown (`name`, `about`).

const (
	// DefaultProposalTemplate es la de un solo archivo, la que precarga el formulario si no se pide otra.
	DefaultProposalTemplate = "predeterminada"
	// NoProposalTemplate es «sin plantilla»; un archivo no puede llamarse así.
	NoProposalTemplate = "-"

	MaxProposalTemplates     = 20       // archivos con nombre que se leen
	MaxProposalTemplateBytes = 32 << 10 // cada archivo
	maxProposalTemplatesSize = 256 << 10
)

// ProposalTemplateDirs son las carpetas de las plantillas con nombre, en minúsculas y en orden de preferencia.
var ProposalTemplateDirs = []string{".jighub/propuesta_template/", ".github/pull_request_template/"}

// ProposalTemplate es una plantilla de propuesta. Todo lo escribe quien mantiene el proyecto.
type ProposalTemplate struct {
	Slug  string // nombre del archivo sin extensión, o DefaultProposalTemplate
	Name  string
	About string
	Path  string // ruta en el proyecto
	Body  string
	From  string // «organización/perfil» si es heredada; vacío si es del proyecto
}

// HasProposalTemplates dice si el proyecto trae alguna plantilla de propuesta: con una propia, aunque no se pueda leer, no hereda
// las del proyecto `perfil`.
func HasProposalTemplates(root map[string]string) bool {
	for _, n := range ProposalTemplateNames {
		if _, found := root[n]; found {
			return true
		}
	}
	return len(namedProposalTemplates(root)) > 0
}

// NameIn es Name en el idioma de ctx: solo se traducen los que pone jighub; el resto es de quien escribió la plantilla.
func (t ProposalTemplate) NameIn(ctx context.Context) string {
	if t.Slug == DefaultProposalTemplate {
		for _, x := range []idioma.Texto{textos.ComunidadDominioPlantillaOrg, textos.ComunidadDominioPlantillaProyecto} {
			if t.Name == x.En(idioma.ES) {
				return x.T(ctx)
			}
		}
	}
	return t.Name
}

// InheritedTemplates son las plantillas del proyecto `perfil` (from) vistas desde un proyecto que no trae ninguna. No toca list.
func InheritedTemplates(list []ProposalTemplate, from string) []ProposalTemplate {
	out := make([]ProposalTemplate, len(list))
	for i, t := range list {
		if t.From = from; t.Slug == DefaultProposalTemplate {
			t.Name = textos.ComunidadDominioPlantillaOrg.En(idioma.ES)
		}
		out[i] = t
	}
	return out
}

// ProposalTemplates arma las plantillas de un proyecto con sus rutas (RootFiles): primero la de siempre y luego las que tienen
// nombre, por archivo. `read` devuelve false con lo que no se puede leer, no es texto o pasa de MaxProposalTemplateBytes.
func ProposalTemplates(root map[string]string, read func(path string) (string, bool)) []ProposalTemplate {
	var out []ProposalTemplate
	seen := map[string]bool{NoProposalTemplate: true}
	for _, n := range ProposalTemplateNames {
		if path, found := root[n]; found {
			if text, ok := read(path); ok {
				out = append(out, ProposalTemplate{Slug: DefaultProposalTemplate, Name: textos.ComunidadDominioPlantillaProyecto.En(idioma.ES), Path: path, Body: text})
				seen[DefaultProposalTemplate] = true
				break
			}
		}
	}
	size := 0
	for i, path := range namedProposalTemplates(root) {
		if i == MaxProposalTemplates {
			break
		}
		slug := path[strings.LastIndex(path, "/")+1 : len(path)-len(".md")]
		if len(slug) > 80 || seen[slug] {
			continue
		}
		text, ok := read(path)
		if !ok {
			continue
		}
		if size += len(text); size > maxProposalTemplatesSize {
			break
		}
		t := issues.ParseTemplate(slug, text)
		seen[slug] = true
		out = append(out, ProposalTemplate{Slug: slug, Name: cutRunes(t.Name, 80), About: cutRunes(t.About, 200), Path: path, Body: t.Body})
	}
	return out
}

// namedProposalTemplates son las rutas de los `.md` que hay directamente en las carpetas de plantillas.
func namedProposalTemplates(root map[string]string) []string {
	var out []string
	for _, dir := range ProposalTemplateDirs {
		var here []string
		for low, path := range root {
			if name, ok := strings.CutPrefix(low, dir); ok && !strings.Contains(name, "/") && !strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".md") {
				here = append(here, path)
			}
		}
		sort.Strings(here)
		out = append(out, here...)
	}
	return out
}

func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
