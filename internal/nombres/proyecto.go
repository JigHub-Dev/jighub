package nombres

import "regexp"

// El nombre de un proyecto se guarda y se enseña como lo escribió la persona; dos del mismo dueño que solo cambian en
// mayúsculas son el mismo. Se comparan siempre por su clave (Key; en la base, jighub_clave), que es también el nombre en jig.

var project = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,60}$`)

// reservedProjects son direcciones que bajo /{org}/ ya son de otra cosa.
var reservedProjects = map[string]bool{"tableros": true, "tarjeta.png": true}

// Key baja A-Z y nada más: strings.ToLower plegaría en a-z letras de fuera (la K del kelvin).
func Key(name string) string {
	b := []byte(name)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// SameProject dice si dos escrituras nombran al mismo proyecto de un dueño.
func SameProject(a, b string) bool { return Key(a) == Key(b) }

// ValidProject dice si name sirve como nombre de proyecto.
func ValidProject(name string) bool { return project.MatchString(name) }

// ReservedProject dice si name, escrito como sea, está reservado.
func ReservedProject(name string) bool { return reservedProjects[Key(name)] }
