package issues

// Las piezas del lenguaje de búsqueda de los issues, para quien lee el mismo lenguaje en otro sitio (las discusiones,
// internal/codesearch/discusiones_filtros.go).

// SplitTerms parte una búsqueda en sus términos: por espacios que van fuera de comillas.
func SplitTerms(q string) []string { return splitTokens(q) }

// UnquoteTerm quita las comillas de un valor.
func UnquoteTerm(v string) string { return unquote(v) }

// ListValues parte `a,b` por las comas que van fuera de comillas.
func ListValues(v string) []string { return splitList(v) }
