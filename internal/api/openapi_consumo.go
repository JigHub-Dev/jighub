package api

// Las entradas de …/consumption (consumo.go).

func init() {
	const free = " `used`, `remaining` y `frees_at` salen de los mismos contadores que deciden los 429 y 409; preguntar no gasta más que la propia petición. `limit` 0 es sin tope. Un tope por tiempo trae `window_seconds`, y `frees_at` es cuándo vuelve a haber sitio (si no queda) o cuándo se libera lo primero gastado; los demás dicen en `frees` cómo se liberan."
	docs["GET /api/v1/user/consumption"] = opDoc{Tag: tCuenta, Summary: "Cuánto llevas de cada tope de tu cuenta", Resp: consumptionListJSON{},
		Desc: "Peticiones, envíos, textos, proyectos, propuestas, discusiones y reportes; a un agente, además, sus topes de entradas. Un agente gasta de la cuenta de quien responde por él, y `counts_against` lo dice. Los de agentes propios, invitaciones y espacio son de una persona y piden `user.read` en un token sin acotar (si no, `partial`)." + free}
	docs["GET /api/v1/projects/{org}/{project}/consumption"] = opDoc{Tag: tProys, Summary: "Los topes que te tocan en un proyecto", Resp: consumptionListJSON{},
		Desc: "Lo que llevas de cada tope según tengas rol en el proyecto o no, lo que tienes abierto frente a sus máximos y las preguntas de tus agentes en él. No dice nada de otras cuentas." + free}
	docs["GET /api/v1/orgs/{org}/consumption"] = opDoc{Tag: tOrgs, Summary: "Cuánto llevan la organización y sus agentes", Resp: consumptionListJSON{},
		Desc: "Lo del plan, las invitaciones sin contestar y lo que gastan los agentes de la organización, que cuenta contra ella. Solo quienes la dirigen, con `org.read`. El espacio no sale si es de quien la creó y lo comparte con sus otras organizaciones." + free}
}
