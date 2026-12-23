package mcpsrv

// Lo que escribe la herramienta react, para la tabla de permisos_test.go.
func init() {
	h := herramientas["react_release"]
	h.args = []map[string]any{{"project": "a/b", "emoji": "+1", "issue": 1}, {"project": "a/b", "emoji": "+1", "proposal": 2},
		{"project": "a/b", "emoji": "+1", "change": 3}, {"project": "a/b", "emoji": "+1", "discussion": 4, "remove": true}}
	h.escribe = []string{"POST /api/v1/projects/a/b/issues/1/reactions", "POST /api/v1/projects/a/b/proposals/2/reactions",
		"POST /api/v1/projects/a/b/changes/3/reactions", "DELETE /api/v1/projects/a/b/discussions/4/reactions"}
	herramientas["react"] = h
}
