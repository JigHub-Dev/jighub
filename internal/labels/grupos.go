package labels

// Grupos exclusivos: en una etiqueta «grupo::valor» (como en GitLab), lo de antes del último «::» es su grupo, y un issue,
// propuesta, cambio o discusión lleva como mucho una de cada grupo: ponerle otra quita la anterior. Con un solo «:»
// (prioridad:alta) las etiquetas se siguen acumulando. No hay ajuste ni tabla: lo dice el nombre.

import "strings"

// Group es el grupo exclusivo de un nombre de etiqueta; vacío si no tiene.
func Group(name string) string {
	i := strings.LastIndex(name, "::")
	if i <= 0 || strings.TrimSpace(name[i+2:]) == "" {
		return ""
	}
	return strings.TrimSpace(name[:i])
}

// SameGroup dice si dos nombres de etiqueta se excluyen: el mismo grupo, sin distinguir mayúsculas.
func SameGroup(a, b string) bool {
	g := Group(a)
	return g != "" && strings.EqualFold(g, Group(b))
}

// ExclusiveGroup es el grupo del que solo se puede llevar una etiqueta a la vez, o vacío.
func (l Label) ExclusiveGroup() string { return Group(l.Name) }
