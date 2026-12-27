// Package jigdops es la lista de operaciones del protocolo que el servidor de jighub atiende. Lo que no está aquí es del `jigd` de
// la persona (carpetas de trabajo, ejecutar comandos, escribir en disco) y ni jighub ni sus pruebas lo piden: el cliente no lo
// envía (internal/jigd) y el servidor de las pruebas lo niega (internal/jigdtest). Tabla y quién llama a cada una:
// docs/diseno/SEPARACION-OPERACIONES.md.
package jigdops

var server = map[string]bool{}

func init() {
	for _, ops := range [][]string{
		// Comunes a los dos programas.
		{"ping", "health", "projects", "project_create", "project_copy", "project_delete", "project_info", "derivatives",
			"git_mirror", "git_index", "git_bundle", "blob_missing", "blob_put", "land", "graft", "revert",
			"log", "show", "diff", "cat", "tree", "blame", "why", "search", "events", "board", "folders", "queue", "runs", "tests",
			"concerns", "note", "markers", "mark_create", "mark_move", "mark_delete", "trunks", "trunk_create", "trunk_close",
			"approvals", "approval", "approval_policy", "zone_for", "approve", "reject",
			"verify_status", "verify_now", "verify_cancel", "verify_dismiss", "verify_accept_rules", "verify_forget",
			"stats", "cuts", "cuts_report", "cuts_resolve", "gc", "presence", "notices", "notice_claim", "notice_close",
			"freeze_set", "freeze_remove", "freezes"},
		// jighub ya no la pide; el servidor de las pruebas la usa para sembrar proyectos grandes (internal/jigdtest).
		{"git_import"},
		// Solo del servidor: red, tokens, cuotas y runners.
		{"project_access", "project_group", "project_quota", "usage", "trunk_tree", "trunk_records", "trunk_blobs", "push_state", "push_unlink",
			"runner_list", "runner_allow", "runner_revoke", "runner_revoked", "token_revoke", "runner_claim", "runner_heartbeat", "job_tree", "blob_get", "runner_result"},
		// El buscador de código de jighubd; sin él se busca en PostgreSQL.
		{"code_search"},
		// La lista entera de archivos, de jighubd; sin ella se pide carpeta por carpeta.
		{"tree_files"},
		// Tareas en runners: pedidas a jig, que todavía no las tiene.
		{"task_list", "job_submit", "job_status", "job_cancel"},
	} {
		for _, op := range ops {
			server[op] = true
		}
	}
}

// Allowed dice si el servidor atiende op.
func Allowed(op string) bool { return server[op] }
