package symbols

// Lo que necesita quien analiza importaciones (internal/usos) del mismo tratamiento del texto que usa el índice.

// Mask devuelve src con comentarios y cadenas en blanco, conservando los bytes de cada posición y los saltos de línea. Un
// lenguaje sin reglas propias (Go, entre ellos) vuelve tal cual.
func Mask(lang, src string) string {
	if cfg, ok := maskOf(lang); ok {
		return mask(src, cfg)
	}
	return src
}

// Normalize deja los finales de línea en `\n`.
func Normalize(src []byte) string { return normalize(src) }

// LineText es una línea lista para enseñar: sin sangría, cortada y con las claves reconocidas tapadas.
func LineText(line string) string { return lineText(line) }
