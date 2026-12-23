package vcuentas

// untestedReason dice en palabras por qué nadie está probando.
func untestedReason(reason string) string {
	switch reason {
	case "no_runner":
		return "no hay ningún runner conectado"
	case "no_matching_runner":
		return "ningún runner conectado tiene las etiquetas que pide el proyecto"
	}
	return reason
}
