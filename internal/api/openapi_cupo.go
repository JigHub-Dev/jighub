package api

// La entrada de GET /api/v1/rate_limit (limite_consulta.go).

func init() {
	docs[rateLimitRoute] = opDoc{Tag: tCuenta, Summary: "Cuánto cupo te queda", Public: true, Resp: rateLimitJSON{},
		Desc: "El cupo por minuto de quien llama y cuándo se repone (`reset`, en segundos Unix). Preguntar no gasta una petición y vale cualquier token, o ninguno (entonces, el de tu dirección). `resources.core` es el que antes se va a acabar y `rate` repite lo mismo; `limit` 0 es sin tope. Un agente de una organización ve además su parte (`agent`) y el cupo común (`org_agents`). En cloud, `organizations` trae el tope de cada organización tuya que el token puede ver (`org.read`). Solo lo tuyo."}
}
