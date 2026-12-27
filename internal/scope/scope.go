// Package scope arma los alcances (`scope`) que entiende jigd, en el único formato que existe (A7 de P5):
//
//	all:<qué>                      todos los proyectos y las operaciones del servidor entero
//	project:<nombre>:<qué>         solo ese proyecto
//	project:<nombre>:land:<tronco> `land` en ese proyecto, escribiendo solo en ese tronco (solo `land`; no hay forma `all:`)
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
	Tokens  = "tokens"  // cortar lo ya firmado para una cuenta (token_revoke); jig solo lo admite como `all:tokens`

	// TrunkClose no es una clase: jig admite en un alcance el nombre de una sola operación, y este solo deja cerrar un tronco.
	TrunkClose = "trunk_close"
	// Reject tampoco: solo deja rechazar, no aprobar. Con él retira alguien lo que escribió (internal/approvals).
	Reject = "reject"
	// VerifyNow tampoco: solo deja pedir una verificación, no cancelarla ni tocar sus reglas, que son de `admin`.
	VerifyNow = "verify_now"
)

// All es el alcance de una operación sobre todos los proyectos.
func All(op string) string { return "all:" + op }

// Project es el alcance de una operación sobre un proyecto.
func Project(name, op string) string { return "project:" + name + ":" + op }

// LandTrunk es `land` en un proyecto limitado a un tronco. Quien lo emite comprueba antes ValidTrunk y que jigd lo entienda
// (un jigd anterior no concede `land` por él).
func LandTrunk(project, trunk string) string { return Project(project, Land) + ":" + trunk }

// ValidTrunk dice si ese nombre de tronco cabe en un alcance: de 1 a 64 de `a-z 0-9 . _ / -`, sin «:».
func ValidTrunk(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '/' || r == '-') {
			return false
		}
	}
	return true
}

// Parse parte un alcance de un proyecto. trunk solo va en `project:<nombre>:land:<tronco>`. Los demás (`all:…`, o algo que no sea
// una de las formas) dan ok=false. Nadie mira el final de un alcance con HasSuffix: un tronco puede llamarse «read».
func Parse(s string) (project, op, trunk string, ok bool) {
	parts := strings.Split(s, ":")
	if len(parts) < 3 || parts[0] != "project" {
		return "", "", "", false
	}
	switch {
	case len(parts) == 3:
		return parts[1], parts[2], "", true
	case len(parts) == 4 && parts[2] == Land && ValidTrunk(parts[3]):
		return parts[1], Land, parts[3], true
	}
	return "", "", "", false
}

// IsRead dice si el alcance solo deja leer.
func IsRead(s string) bool {
	if s == All(Read) {
		return true
	}
	_, op, _, ok := Parse(s)
	return ok && op == Read
}

// Intersect es lo que conceden a la vez dos listas de alcances: `land` entero en una y un tronco en la otra es ese tronco.
func Intersect(a, b []string) []string {
	have := map[string]bool{}
	for _, y := range b {
		have[y] = true
	}
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, x := range a {
		if have[x] {
			add(x)
			continue
		}
		name, op, trunk, ok := Parse(x)
		switch {
		case !ok || op != Land:
		case trunk != "":
			if have[Project(name, Land)] {
				add(x)
			}
		default:
			for _, y := range b {
				if n, o, t, ok := Parse(y); ok && n == name && o == Land && t != "" {
					add(y)
				}
			}
		}
	}
	return out
}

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
