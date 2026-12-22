// Package scope arma los alcances (`scope`) que entiende jigd, en el único formato que existe (A7 de P5):
//
//	all:<qué>               todos los proyectos y las operaciones del servidor entero
//	project:<nombre>:<qué>  solo ese proyecto
//
// Un nombre de proyecto de jigd no puede llevar «:», así que lo que va entre `project:` y el último «:» es siempre el
// proyecto, se llame como se llame. Quien emite tokens (internal/tokens) y quien los pide (internal/jigd) usan estas funciones:
// no se escribe un alcance a mano en ningún otro sitio.
package scope

import "strings"

// Operaciones (clases) de jigd que jighub usa.
const (
	Read    = "read"
	Note    = "note"
	Land    = "land"
	Approve = "approve"
	Create  = "create"  // hacer proyectos nuevos (`all:create`; project_copy)
	Admin   = "admin"   // operaciones de administración de un proyecto (project_access)
	Run     = "run"     // pedir y entregar trabajos de verificación de un proyecto (runners, P16 §4.4)
	Trunk   = "trunk"   // troncos, marcadores e injertos
	Runners = "runners" // revocar runners
	Jobs    = "jobs"    // encolar, consultar y cancelar tareas en los runners de un proyecto

	// TrunkClose no es una clase: jig admite en un alcance el nombre de una sola operación, y este solo deja cerrar un tronco.
	TrunkClose = "trunk_close"
	// Reject tampoco: solo deja rechazar, no aprobar. Con él retira alguien lo que escribió (internal/approvals).
	Reject = "reject"
)

// All es el alcance de una operación sobre todos los proyectos.
func All(op string) string { return "all:" + op }

// Project es el alcance de una operación sobre un proyecto.
func Project(name, op string) string { return "project:" + name + ":" + op }

// ValidProject dice si jigd admite ese nombre de proyecto: letras, cifras, «-», «_» y «.», sin empezar por «.».
func ValidProject(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") {
		return false
	}
	for _, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.'
		if !ok {
			return false
		}
	}
	return true
}
