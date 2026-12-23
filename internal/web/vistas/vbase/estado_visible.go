package vbase

import (
	"strings"
)

// estadoDe es el estado de esa cuenta en m (vacío si no tiene o no se puede ver).
func EstadoDe(m map[string]StatusVM, name string) StatusVM {
	return m[strings.ToLower(strings.TrimPrefix(name, "@"))]
}

// nombreConEstado es el texto de una opción de una lista desplegable, donde no cabe más que texto.
func NombreConEstado(m map[string]StatusVM, name string) string {
	st := EstadoDe(m, name)
	var parts []string
	for _, p := range []string{st.AvailLabel, st.Message, st.Until} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if st.Empty() || len(parts) == 0 {
		return name
	}
	return name + " (" + strings.Join(parts, ", ") + ")"
}
