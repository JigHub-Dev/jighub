// Package secciones dice qué secciones opcionales de un proyecto están encendidas y qué rutas son de cada una
// (docs/diseno/secciones-del-proyecto.md). Las puertas de la web (Server.project) y de la API (API.any y API.need)
// preguntan aquí: una ruta nueva bajo el prefijo de una sección queda cubierta sola.
package secciones

import (
	"strings"

	"jighub/internal/store"
)

// Section es una sección que se puede apagar.
type Section string

const (
	Issues      Section = "issues"
	Wiki        Section = "wiki"
	Discussions Section = "discusiones"
)

// Off dice si el proyecto tiene la sección apagada.
func Off(p store.Project, s Section) bool {
	switch s {
	case Issues:
		return p.IssuesOff
	case Wiki:
		return p.WikiOff
	case Discussions:
		return !p.DiscussionsOn
	}
	return false
}

// FirstOff es la primera apagada de las que se piden.
func FirstOff(p store.Project, ss []Section) (Section, bool) {
	for _, s := range ss {
		if Off(p, s) {
			return s, true
		}
	}
	return "", false
}

// Name es cómo se llama la sección en pantalla.
func (s Section) Name() string {
	switch s {
	case Issues:
		return "Issues"
	case Wiki:
		return "Wiki"
	case Discussions:
		return "Discusiones"
	}
	return string(s)
}

// El primer tramo de la ruta, después del proyecto, de cada sección.
var webRoots = map[string]Section{
	"issues": Issues, "hitos": Issues, "filtros": Issues, "preguntas": Issues,
	"wiki":        Wiki,
	"discusiones": Discussions, "discusiones.atom": Discussions,
}

var apiRoots = map[string]Section{
	"issues": Issues, "milestones": Issues, "issue-filters": Issues, "issue-templates": Issues,
	"issue-exports": Issues, "issue-imports": Issues, "issue-types": Issues, "issue-images": Issues, "queue": Issues, "questions": Issues,
	"wiki":        Wiki,
	"discussions": Discussions, "discussion-categories": Discussions,
}

// Web son las secciones que tienen que estar encendidas para una ruta web, por el patrón con que se registró
// («GET /{org}/{proj}/wiki/{slug}»): la dirección llega decodificada y no sirve para decidir.
func Web(pattern string) []Section {
	rest, ok := after(pattern, "/{org}/{proj}/")
	if !ok {
		return nil
	}
	parts := strings.Split(rest, "/")
	if len(parts) > 1 {
		switch parts[0] + "/" + parts[1] {
		case "vivo/issue", "trabajo/issue":
			return []Section{Issues}
		case "vivo/discussion", "ajustes/discusiones":
			return []Section{Discussions}
		}
	}
	s, ok := webRoots[parts[0]]
	if !ok {
		return nil
	}
	if s == Discussions && parts[len(parts)-1] == "convertir" { // convertir crea un issue
		return []Section{Discussions, Issues}
	}
	return []Section{s}
}

// API es lo mismo para las rutas de /api/v1.
func API(pattern string) []Section {
	rest, ok := after(pattern, "/api/v1/projects/{org}/{project}/")
	if !ok {
		return nil
	}
	root, _, _ := strings.Cut(rest, "/")
	if s, ok := apiRoots[root]; ok {
		return []Section{s}
	}
	return nil
}

// after quita el método y el prefijo de un patrón de http.ServeMux.
func after(pattern, prefix string) (string, bool) {
	if _, path, ok := strings.Cut(pattern, " "); ok {
		pattern = path
	}
	return strings.CutPrefix(pattern, prefix)
}

// ForSubject son las secciones de un asunto de la conversación («issue», «wiki», «discussion»). Lo demás no tiene.
func ForSubject(kind string) []Section {
	switch kind {
	case "issue":
		return []Section{Issues}
	case "wiki":
		return []Section{Wiki}
	case "discussion":
		return []Section{Discussions}
	}
	return nil
}
