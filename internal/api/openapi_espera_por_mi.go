package api

import "jighub/internal/authz"

// Documentación OpenAPI de lo que espera por mí (espera_por_mi.go).

func init() {
	docs["GET /api/v1/user/waiting"] = opDoc{Tag: tProps, Summary: "Qué espera por mí", Perm: authz.UserRead, Resp: waitingJSON{},
		Query: []Param{{Name: "limit", In: "query", Type: "integer", Desc: "Cosas por página: 50 sin pedir nada, 200 como mucho."},
			{Name: "cursor", In: "query", Type: "string", Desc: "El `next_cursor` de la página anterior."},
			{Name: "project", In: "query", Type: "string", Desc: "Solo las de un proyecto, `organización/proyecto`; lo que es de la cuenta queda fuera."},
			{Name: "kind", In: "query", Type: "string", Desc: "Solo un tipo (`kind`). `counts` sigue contando todos."},
			{Name: "snoozed", In: "query", Type: "boolean", Desc: "`true`: las que dejaste para después, en vez de las demás."},
			{Name: "summary", In: "query", Type: "boolean", Desc: "`true`: solo cuánto espera (`total`, `stopped`, `counts`, `snoozed`, `snoozed_stopped`), sin la lista. Sin filtros puede ir hasta medio minuto por detrás."}},
		Desc: "Todo lo que pide algo a quien lleva el token en los proyectos que puede leer, una vez cada cosa: preguntas de agentes, cambios retenidos por una zona, despliegues, propuestas y cambios por revisar, publicaciones y reversiones retenidas, tareas por aprobar, frenos, colas atascadas, incidentes sin nadie a cargo y las colas de comunidad. Lo que solo informa no sale. Primero lo que tiene a alguien o algo parado (`stopped`) y, dentro, lo que lleva más esperando. De cada una: `ask` (qué se pide), `request` (el pedido: un issue con sub-issues, `number`, o, para un cambio que no es de ninguno, el pedido automático de `…/auto-requests`, `change`; si no consta, no está), `since`, `if_unanswered` y `answers`. Esta ruta no escribe: cada respuesta trae la ruta de la API (`method`, `path`, `body` y los campos de `needs`) que la hace, con sus permisos, y la orden de `jh` y la herramienta de `/mcp` si las hay; lo que pide una persona en la web trae solo `web_form` y `url`. `total`, `left` y `counts` dicen cuánto queda fuera de la página; con `truncated` alguna fuente llegó a su tope y hay más. Un token de agente ve lo del agente. Lo dejado para después no entra en `items` ni en `total`: se cuenta en `snoozed` y `snoozed_stopped`. Lo que sale aquí no se repite en `GET /api/v1/user/notifications`."}
	docs["PUT /api/v1/user/waiting/snooze"] = opDoc{Tag: tProps, Summary: "Dejar para después algo de lo que espera", Perm: authz.UserNotifications, Body: waitingSnooze{}, Resp: waitingSnoozed{},
		Desc: "`ref` es el de `GET /api/v1/user/waiting`; `until` es `1h`, `manana`, `semana`, una fecha RFC 3339 de aquí a un año, o vacío para traerla de vuelta. No cambia quién puede contestarla ni lo que pasa si nadie contesta. Vuelve antes de su hora si empieza a tener a alguien parado y, una pregunta, una hora antes de caducar. Solo una persona: un token de agente recibe 403."}
}
