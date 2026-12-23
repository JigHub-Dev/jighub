package mcpsrv

// Lo que pide find_duplicates, para la tabla de permisos_test.go.
func init() {
	busca := herramientas["list_issues"]
	busca.args = []map[string]any{{"project": "a/b", "title": "x"}, {"project": "a/b", "title": "x", "discussion": true}}
	busca.escribe = nil
	herramientas["find_duplicates"] = busca
}
