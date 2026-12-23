package api

import "jighub/internal/authz"

// Documentación OpenAPI del informe de uso (uso_instalacion.go).
func init() {
	docs["GET /api/v1/instance/usage"] = opDoc{Tag: tCuenta, Summary: "Informe de uso de la instalación", Perm: authz.InstanceManage, Resp: instanceUsageJSON{},
		Query: []Param{{Name: "inactive_days", In: "query", Type: "integer", Desc: "Días sin actividad a partir de los que una persona cuenta como inactiva (90)."},
			{Name: "format", In: "query", Type: "string", Enum: []string{"json", "csv"}},
			{Name: "section", In: "query", Type: "string", Enum: []string{"organizations", "accounts"}, Desc: "Con `format=csv`, qué tabla."}},
		Desc: "Personas activas, inactivas y desactivadas, agentes, y los miembros, proyectos y espacio de cada organización. La actividad de una persona incluye la de sus agentes. Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones."}
}
