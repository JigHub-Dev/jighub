package highlight

// NombreDeLenguaje es el nombre, tal como se muestra, del lenguaje que alguien escribe por su nombre o alias («go», «ts»,
// «Python»). Vacío si no se conoce.
func NombreDeLenguaje(lang string) string {
	if len(lang) > maxLangName {
		return ""
	}
	l := lexerPorLenguaje(lang)
	if l == nil {
		return ""
	}
	return Etiqueta(l.Config().Name)
}
