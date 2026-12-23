package boards

import "strings"

// Fuera (API, MCP y `jh`) las columnas integradas se nombran en inglés (Builtins.Name); dentro, las vistas guardan la clave
// (ColTitle…) o el id del campo, que es lo que usa la web. Aquí está el paso de uno a otro y lo que se admite, para que lo que
// se anuncia se pueda devolver tal cual.

// BuiltinNames son los nombres de las columnas integradas, en el orden en que se ofrecen.
func BuiltinNames() []string {
	names := make([]string, 0, len(Builtins))
	for _, b := range Builtins {
		names = append(names, b.Name)
	}
	return names
}

// ColumnName es como se dice fuera una clave guardada; un id de campo, o algo que no se reconoce, sale como está.
func ColumnName(key string) string {
	for _, b := range Builtins {
		if b.Key == key {
			return b.Name
		}
	}
	return key
}

// SortNames son los valores por los que se ordena: `ref`, las columnas integradas y los campos por nombre.
func SortNames(fields []Field) []string {
	return withFieldNames(append([]string{ColRef}, BuiltinNames()...), fields)
}

// GroupNames son los valores por los que se agrupa: como SortNames sin `ref` ni el título, que no hacen grupos.
func GroupNames(fields []Field) []string {
	var names []string
	for _, b := range Builtins {
		if b.Key != ColTitle {
			names = append(names, b.Name)
		}
	}
	return withFieldNames(names, fields)
}

func withFieldNames(names []string, fields []Field) []string {
	for _, f := range fields {
		names = append(names, f.Name)
	}
	return names
}

// SortKey traduce lo que manda un programa (`ref`, el nombre de una columna integrada, o el id o el nombre de un campo) a lo
// que se guarda. El nombre integrado exacto manda sobre un campo que se llame igual: a ese se llega por su id.
func SortKey(fields []Field, s string) (string, bool) {
	if s == ColRef {
		return ColRef, true
	}
	for _, b := range Builtins {
		if b.Name == s {
			return b.Key, true
		}
	}
	for _, f := range fields {
		if f.ID.String() == s {
			return s, true
		}
	}
	for _, f := range fields {
		if strings.EqualFold(f.Name, s) {
			return f.ID.String(), true
		}
	}
	return "", false
}

// GroupKey es SortKey para agrupar.
func GroupKey(fields []Field, s string) (string, bool) {
	key, ok := SortKey(fields, s)
	if key == ColRef || key == ColTitle {
		return "", false
	}
	return key, ok
}
