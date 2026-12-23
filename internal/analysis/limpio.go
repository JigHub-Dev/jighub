package analysis

// CleanText y CleanPath son las reglas de clean.go para quien guarda texto y rutas de otros informes (internal/testresults).

// CleanText deja s sin caracteres de control ni invisibles y con max runas como mucho; multiline admite saltos de línea.
func CleanText(s string, max int, multiline bool) string { return clip(s, max, multiline) }

// CleanPath deja raw como ruta relativa del proyecto, o "" si no lo es; strip es el principio que sobra.
func CleanPath(raw, strip string) string { return cleanPath(raw, strip, false) }
