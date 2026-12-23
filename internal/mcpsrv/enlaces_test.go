package mcpsrv

// Lo que escribe link_issue, para la tabla de permisos_test.go. Quitar sin enlace no escribe (la API falsa no da ninguno).
func init() {
	h := herramientas["react_release"]
	h.args = []map[string]any{{"project": "a/b", "change": 3, "issue": 1}, {"project": "a/b", "change": 3, "issue": 1, "remove": true}}
	h.escribe = []string{"POST /api/v1/projects/a/b/changes/3/links"}
	herramientas["link_issue"] = h
}

// list_citations solo lee.
func init() {
	herramientas["list_citations"] = herramientas["list_boards"]
	h := herramientas["list_citations"]
	h.args = []map[string]any{{"project": "a/b", "change": 3}, {"project": "a/b", "issue": 1}, {"project": "a/b", "proposal": 2}}
	herramientas["list_citations"] = h
}
