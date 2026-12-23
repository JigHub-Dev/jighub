package api

import "jighub/internal/authz"

// Documentación OpenAPI del registro de auditoría (auditoria_registro.go).
func init() {
	filters := []Param{
		{Name: "q", In: "query", Type: "string", Desc: "Texto a buscar en el recurso y el detalle."},
		{Name: "action", In: "query", Type: "string", Desc: "Nombre de la acción, por ejemplo `org.member.added`."},
		{Name: "actor", In: "query", Type: "string", Desc: "Cuenta que lo hizo."},
		{Name: "result", In: "query", Type: "string", Enum: []string{"ok", "denied", "error"}},
		{Name: "resource_kind", In: "query", Type: "string"},
		{Name: "resource_id", In: "query", Type: "string"},
		{Name: "from", In: "query", Type: "string", Desc: "AAAA-MM-DD o RFC 3339. Sin él, los últimos 30 días."},
		{Name: "until", In: "query", Type: "string", Desc: "AAAA-MM-DD (incluido) o RFC 3339 (excluido)."},
	}
	const who = "Solo un dueño de la organización (con un token, el permiso se marca). Un token limitado a proyectos no sirve."
	docs["GET /api/v1/orgs/{org}/audit-log"] = opDoc{Tag: tOrgs, Summary: "Buscar en la auditoría", Perm: authz.OrgAudit, List: true, Resp: auditEventJSON{},
		Query: append(append([]Param{}, filters...), paged()...), Desc: who + " Los hechos más nuevos primero."}
	docs["GET /api/v1/orgs/{org}/audit-log/export"] = opDoc{Tag: tOrgs, Summary: "Exportar la auditoría", Perm: authz.OrgAudit, Download: "application/x-ndjson",
		Query: append(append([]Param{}, filters...), Param{Name: "format", In: "query", Type: "string", Enum: []string{"jsonl", "csv"}, Desc: "Por omisión, `jsonl`."}),
		Desc:  who + " Hasta 100 000 hechos (`X-Truncated`). La descarga queda anotada en la auditoría."}
	const operator = "La de toda la instalación, también los hechos que no son de ninguna organización. Solo la persona que la administra, con un token sin recortar que lleve marcados org.audit.read e instance.manage."
	docs["GET /api/v1/instance/audit-log"] = opDoc{Tag: tCuenta, Summary: "Buscar en la auditoría de la instalación", Perm: authz.OrgAudit, List: true, Resp: auditEventJSON{},
		Query: append(append([]Param{}, filters...), paged()...), Desc: operator + " Los hechos más nuevos primero."}
	docs["GET /api/v1/instance/audit-log/export"] = opDoc{Tag: tCuenta, Summary: "Exportar la auditoría de la instalación", Perm: authz.OrgAudit, Download: "application/x-ndjson",
		Query: append(append([]Param{}, filters...), Param{Name: "format", In: "query", Type: "string", Enum: []string{"jsonl", "csv"}, Desc: "Por omisión, `jsonl`."}),
		Desc:  operator + " Hasta 100 000 hechos (`X-Truncated`). La descarga queda anotada en la auditoría."}
}
