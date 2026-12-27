// Package secciones dice qué secciones opcionales de un proyecto están encendidas y qué rutas son de cada una
// (docs/diseno/secciones-del-proyecto.md). Las puertas de la web (Server.project) y de la API (API.any y API.need)
// preguntan aquí: una ruta nueva bajo el prefijo de una sección queda cubierta sola.
package secciones

import (
	"context"
	"strings"

	"jighub/internal/store"
	"jighub/internal/textos"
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

// ReadOnly dice si la sección está encendida pero en solo lectura: se ve, no se escribe. Apagada manda el apagado. Los
// issues no tienen este estado.
func ReadOnly(p store.Project, s Section) bool {
	switch s {
	case Wiki:
		return !p.WikiOff && p.WikiReadOnly
	case Discussions:
		return p.DiscussionsOn && p.DiscussionsReadOnly
	}
	return false
}

// propias son las escrituras que valen en solo lectura, por el final del patrón: lo que es de quien llama (seguir,
// recordatorio), el reporte y ocultar una imagen, que protegen y no escriben nada en la sección.
var propias = []string{
	"/discusiones/{n}/suscripcion", "/discusiones/{n}/recordatorio", "/discusiones/{n}/reportar",
	"/wiki/-/imagen/{id}/ocultar", "/wiki/-/imagen/{id}/mostrar",
	"/discussions/{number}/subscription", "/discussions/{number}/reminder",
	"/discussion-categories/{slug}/follow", "/discussion-labels/{label}/follow",
	"/discusiones-leidas", "/discussions/visit-all", "/discussions/{number}/visit",
	"/save-for-later",
}

// Locked es la sección en solo lectura que frena esta petición. ss son las de la ruta (Web o API). Leer nunca se frena.
func Locked(p store.Project, ss []Section, method, pattern string) (Section, bool) {
	switch method {
	case "GET", "HEAD", "OPTIONS":
		return "", false
	}
	for _, suffix := range propias {
		if strings.HasSuffix(pattern, suffix) {
			return "", false
		}
	}
	for _, s := range ss {
		if ReadOnly(p, s) {
			return s, true
		}
	}
	return "", false
}

// ReadOnlyText es el aviso de una escritura en una sección en solo lectura.
func (s Section) ReadOnlyText() string { return s.ReadOnlyTextIn(textos.ProyectoBaseBEnEspanol) }

// ReadOnlyTextIn es ReadOnlyText en el idioma de ctx.
func (s Section) ReadOnlyTextIn(ctx context.Context) string {
	return textos.ProyectoBaseBSeccionSoloLectura.T(ctx, s.NameIn(ctx))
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
func (s Section) Name() string { return s.NameIn(textos.ProyectoBaseBEnEspanol) }

// NameIn es Name en el idioma de ctx.
func (s Section) NameIn(ctx context.Context) string {
	switch s {
	case Issues:
		return textos.ProyectoBaseBSeccionIssues.T(ctx)
	case Wiki:
		return textos.ProyectoBaseBSeccionWiki.T(ctx)
	case Discussions:
		return textos.ProyectoBaseBSeccionDiscusiones.T(ctx)
	}
	return string(s)
}

// El primer tramo de la ruta, después del proyecto, de cada sección.
var webRoots = map[string]Section{
	"issues": Issues, "hitos": Issues, "filtros": Issues, "preguntas": Issues, "para-empezar.atom": Issues,
	"wiki": Wiki, "wiki.atom": Wiki,
	"discusiones": Discussions, "discusiones.atom": Discussions, "discusiones-leidas": Discussions,
}

var apiRoots = map[string]Section{
	"issues": Issues, "milestones": Issues, "issue-filters": Issues, "issue-templates": Issues,
	"issue-exports": Issues, "issue-imports": Issues, "issue-source-imports": Issues, "issue-types": Issues, "issue-images": Issues, "queue": Issues, "questions": Issues, "requests": Issues,
	"wiki":        Wiki,
	"discussions": Discussions, "discussion-categories": Discussions, "discussion-labels": Discussions,
}

// Las descargas de lo subido viven bajo /issues pero también sirven la conversación de un cambio (un pull request migrado):
// pasan la puerta, y con Issues apagado conv solo entrega lo que no sea de un issue (conv.Viewer.SinIssues).
var abiertas = map[string]bool{
	"GET /{org}/{proj}/issues/-/imagen/{id}":                 true,
	"GET /{org}/{proj}/issues/-/archivo/{id}":                true,
	"GET /api/v1/projects/{org}/{project}/issue-images/{id}": true,
}

// Web son las secciones que tienen que estar encendidas para una ruta web, por el patrón con que se registró
// («GET /{org}/{proj}/wiki/{slug}»): la dirección llega decodificada y no sirve para decidir.
func Web(pattern string) []Section {
	if abiertas[pattern] {
		return nil
	}
	rest, ok := after(pattern, "/{org}/{proj}/")
	if !ok {
		return nil
	}
	parts := strings.Split(rest, "/")
	if len(parts) > 1 {
		switch parts[0] + "/" + parts[1] {
		case "vivo/issue", "trabajo/issue", "ajustes/preguntas", "ajustes/cola":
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
	if abiertas[pattern] {
		return nil
	}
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
