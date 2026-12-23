package api

import (
	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Documentación OpenAPI de la revisión de accesos (revision_de_accesos.go).
func init() {
	docs["GET /api/v1/orgs/{org}/access-review"] = opDoc{Tag: tOrgs, Summary: "Accesos que llevan tiempo sin usarse", Perm: authz.OrgAccessReview, Resp: accounts.AccessReview{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "Días sin uso, de 30 a 365 (90 si no va)."}},
		Desc:  "Solo quien es dueño (con un token, el permiso se marca). `last_used_at` es el último uso anotado y falta si no hay ninguno; `blocked` dice por qué algo no se retira desde aquí."}
	docs["POST /api/v1/orgs/{org}/access-review"] = opDoc{Tag: tOrgs, Summary: "Retirar accesos sin usar", Perm: authz.OrgAccessReview, Body: accessRemoveIn{}, Resp: accessRemoveJSON{},
		Desc: "Solo se retira lo que está en la revisión de ese plazo y no está bloqueado. Sin `confirm` no cambia nada. Cada clave tiene su resultado: una que falla no para a las demás. Un agente con la marca puede quitar cuentas sin uso; las credenciales las retira una persona."}
	docs["PUT /api/v1/orgs/{org}/access-review/reminder"] = opDoc{Tag: tOrgs, Summary: "Encender o apagar el recordatorio de la revisión", Perm: authz.OrgAccessReview,
		Body: accessReminderJSON{}, Resp: accessReminderJSON{}, Desc: "Con el recordatorio encendido, cada tres meses los dueños reciben un aviso si hay algo sin usar."}
}
