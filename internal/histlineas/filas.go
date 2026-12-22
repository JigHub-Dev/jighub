package histlineas

// MaskedRows lee el diff unificado de un archivo tal como lo da jig y devuelve todas sus filas, sin cortar, con lo que las reglas
// reconocen como clave ya tapado. ok es false si el diff no se puede leer. Lo usa internal/histtexto, que cuenta sobre esto para
// que buscar una clave no diga si está.
func MaskedRows(diff string) (rows []Row, ok bool) {
	lines, _, ok := parse(diff)
	if !ok {
		return nil, false
	}
	mask(lines)
	rows = make([]Row, len(lines))
	for i, l := range lines {
		rows[i] = Row{Kind: l.kind, Old: l.old, New: l.new, Text: l.text}
	}
	return rows, true
}
