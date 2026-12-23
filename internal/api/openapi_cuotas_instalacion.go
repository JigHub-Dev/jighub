package api

import "jighub/internal/authz"

// Documentación OpenAPI de las cuotas que fija quien opera la instalación (cuotas_instalacion.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	const writes = who + " En una instalación de una sola empresa contesta 409: no hay planes ni límites."
	docs["GET "+instanceQuotasPath] = opDoc{Tag: tCuenta, Summary: "Cuotas de una organización", Perm: authz.InstanceManage, Resp: instanceQuotaJSON{},
		Desc: "Plan, uso y límite de cada recurso, con el del plan al lado y la excepción si la hay. `limit` y `plan_limit` null: sin límite. `storage_mb` va en MB y `runs_month` son las ejecuciones de tareas del mes (UTC)." + who}
	docs["PUT "+instanceQuotaPath] = opDoc{Tag: tCuenta, Summary: "Fijar una excepción de cuota", Perm: authz.InstanceManage, Body: instanceQuotaIn{}, Resp: instanceQuotaJSON{},
		Desc: "`resource`: `members`, `projects`, `agents`, `tokens_per_user`, `storage_mb`, `audit_days` o `runs_month`. Va `limit` o `unlimited`, con una `note` opcional. Manda sobre el plan y queda en la auditoría de la organización. Bajar por debajo de lo usado no borra nada: solo frena lo nuevo." + writes}
	docs["DELETE "+instanceQuotaPath] = opDoc{Tag: tCuenta, Summary: "Quitar una excepción de cuota", Perm: authz.InstanceManage, Resp: instanceQuotaJSON{},
		Desc: "Vuelve a valer el límite del plan. 404 si no había excepción." + writes}
	docs["PUT "+instancePlanPath] = opDoc{Tag: tCuenta, Summary: "Poner a una organización en un plan", Perm: authz.InstanceManage, Body: instanceOrgPlanIn{}, Resp: instanceQuotaJSON{},
		Desc: "Sin cobro ni vencimiento. `plans` de GET …/quotas dice cuáles hay. Las excepciones siguen puestas." + writes}
}
