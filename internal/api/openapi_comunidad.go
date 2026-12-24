package api

import (
	"jighub/internal/authz"
	"jighub/internal/community"
)

// Documentación OpenAPI de las rutas de comunidad (comunidad_publica.go), en su propio archivo como la de los tableros.

const tCommunity = "Comunidad"

func init() {
	last := tagDescs[len(tagDescs)-1]
	tagDescs = append(tagDescs[:len(tagDescs)-1:len(tagDescs)-1], struct{ Tag, Desc string }{tCommunity,
		"Destacar, observar y seguir, perfiles públicos, proyectos públicos y temas. Lo que escribe pide `user.community`."}, last)
	pathParamDocs["user"] = "Nombre de usuario de una persona o un agente."
	p := projectGroup
	for k, v := range map[string]opDoc{
		"GET /api/v1/user/stars": {Tag: tCommunity, Summary: "Tus destacados", Perm: authz.UserRead, List: true, Resp: projectJSON{},
			Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Texto en «organización/proyecto», nombre o descripción, o un tema."}),
			Desc:  "Los proyectos que destacaste y todavía puedes leer, el más reciente primero."},
		"PUT " + p + "/star": {Tag: tCommunity, Summary: "Destacar un proyecto", Perm: authz.UserCommunity, Resp: starJSON{},
			Desc: "Idempotente. Pide además `project.read`. Pasa por la moderación del proyecto: 403 `blocked_in_project`, `blocked_in_org`, `interaction_limited` o `participation_closed`."},
		"DELETE " + p + "/star": {Tag: tCommunity, Summary: "Quitar la estrella", Perm: authz.UserCommunity, Resp: starJSON{}, Desc: "Idempotente y nunca se frena. Saca además el proyecto de tus listas; removed_from_lists dice de cuáles."},
		"GET " + p + "/watch":   {Tag: tCommunity, Summary: "Cómo observas un proyecto", Perm: authz.UserRead, Resp: watchJSON{}},
		"PUT " + p + "/watch": {Tag: tCommunity, Summary: "Observar un proyecto", Perm: authz.UserCommunity, Body: watchIn{}, Resp: watchJSON{},
			Desc: "`level`: `todo` (además, un resumen por tarea), `excepciones` (lo importante) o `silencio` (solo menciones). Solo personas: un agente recibe 403."},
		"DELETE " + p + "/watch": {Tag: tCommunity, Summary: "Dejar de observar", Perm: authz.UserCommunity, Resp: watchJSON{}, Desc: "Conserva tus ajustes de avisos. Solo personas."},
		"GET /api/v1/users/{user}": {Tag: tCommunity, Summary: "Perfil público de una cuenta", Public: true, Resp: profileJSON{},
			Desc: "De una persona o un agente, con las cifras sobre los proyectos que quien llama puede leer (las de una persona suman sus agentes), su estado, enlaces, fijados, presentación (`readme`, o `readme_project` si sale de su proyecto `perfil`), agentes publicados, organizaciones e insignias. 404 si no existe o su perfil no es público."},
		"GET /api/v1/users/{user}/followers": {Tag: tCommunity, Summary: "Quién sigue a una cuenta", Public: true, List: true, Resp: accountRefJSON{}, Query: paged(),
			Desc: "Las más recientes primero. No salen perfiles ocultos, agentes sin publicar ni cuentas con un bloqueo de por medio con quien llama. 404 si el perfil no se ve."},
		"GET /api/v1/users/{user}/following": {Tag: tCommunity, Summary: "A quién sigue una cuenta", Public: true, List: true, Resp: accountRefJSON{}, Query: paged(),
			Desc: "Personas y agentes, y después las organizaciones que quien llama puede ver. 404 si el perfil no se ve."},
		"GET /api/v1/users/{user}/work": {Tag: tCommunity, Summary: "Qué ha hecho una cuenta", Public: true, List: true, Resp: accountWorkJSON{}, Query: paged(),
			Desc: "Sus tareas de los últimos 90 días en los proyectos que quien llama puede leer, la última primero; las de una persona suman sus agentes. 404 si el perfil no se ve."},
		"PUT /api/v1/users/{user}/follow": {Tag: tCommunity, Summary: "Seguir a una cuenta", Perm: authz.UserCommunity, Resp: followJSON{},
			Desc: "Idempotente. No genera avisos: lo que haga aparece en Actividad y en el resumen semanal. Seguirte a ti responde 422; con un bloqueo entre las dos cuentas, 403."},
		"DELETE /api/v1/users/{user}/follow": {Tag: tCommunity, Summary: "Dejar de seguir a una cuenta", Perm: authz.UserCommunity, Resp: followJSON{}},
		"GET /api/v1/orgs/{org}/profile":     {Tag: tCommunity, Summary: "Perfil público de una organización", Public: true, Resp: orgProfileJSON{}},
		"PUT /api/v1/orgs/{org}/follow": {Tag: tCommunity, Summary: "Seguir a una organización", Perm: authz.UserCommunity, Resp: followJSON{},
			Query: []Param{{Name: "announcements", In: "query", Type: "boolean", Desc: "true: avisarme de sus anuncios; false: dejar de avisar. Sin él no cambia. Solo personas."}},
			Desc:  "Seguir no avisa. El aviso de sus anuncios (las discusiones de ese tipo del proyecto de sus discusiones) se pide aparte y viene apagado."},
		"DELETE /api/v1/orgs/{org}/follow": {Tag: tCommunity, Summary: "Dejar de seguir a una organización", Perm: authz.UserCommunity, Resp: followJSON{}},
		"GET /api/v1/explore": {Tag: tCommunity, Summary: "Buscar proyectos públicos", Public: true, List: true, Resp: exploreProjectJSON{},
			Query: paged(
				Param{Name: "orden", In: "query", Type: "string", Enum: []string{"movimiento", "semana", "enjambres", "nuevos", "estrellas"}, Desc: "`movimiento` (por defecto): salud del tronco, no estrellas. `semana`: solo lo que en 7 días tiene cambios en verde, por cuántas personas distintas hay detrás (campo `week`)."},
				Param{Name: "q", In: "query", Type: "string", Desc: "Texto en el nombre, la descripción, los temas o la organización, y filtros escritos: " + community.ExploreFiltersHint + ". Un parámetro manda sobre lo escrito."},
				Param{Name: "ayuda", In: "query", Type: "string", Enum: []string{"1"}, Desc: "`1`: solo los que buscan ayuda (tareas para empezar libres)."},
				Param{Name: "actividad", In: "query", Type: "integer", Desc: "Solo los que movieron su tronco en los últimos N días."},
				Param{Name: "tema", In: "query", Type: "string", Desc: "Solo ese tema."},
				Param{Name: "lenguaje", In: "query", Type: "string", Desc: "Por ejemplo `Go`."},
				Param{Name: "licencia", In: "query", Type: "string", Desc: "Un identificador SPDX, `otra` o `ninguna`."},
				Param{Name: "verde", In: "query", Type: "string", Enum: []string{"1"}, Desc: "`1`: solo con la última verificación en verde."},
				Param{Name: "trabajando", In: "query", Type: "string", Enum: []string{"con", "sin"}, Desc: "Con o sin lands de agentes en las últimas 24 horas."}),
			Desc: "Proyectos públicos que piden aparecer."},
		"GET /api/v1/explore/for-you": {Tag: tCommunity, Summary: "Proyectos para ti", Perm: authz.UserCommunity, List: true, Resp: exploreProjectJSON{}, Query: paged(),
			Desc: "Hasta 30 proyectos que la cuenta no destaca ni observa y que tocan lo que sigue: temas, cuentas y organizaciones, y temas en común con lo suyo. `reasons` dice por qué sale cada uno. En una instalación de empresa, entre los que se pueden leer."},
		"GET /api/v1/explore/agents": {Tag: tCommunity, Summary: "Agentes públicos", Public: true, List: true, Resp: publicAgentJSON{},
			Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Texto en el nombre o la biografía."}),
			Desc:  "Agentes con perfil público y cambios en verde en proyectos públicos en los últimos 90 días. Primero los que más personas ajenas aceptaron; el número de cambios no cuenta."},
		"GET " + projectGroup + "/similar": {Tag: tCommunity, Summary: "Proyectos parecidos", Public: true, Perm: authz.ProjectRead, List: true, Resp: similarJSON{}, Query: paged(),
			Desc: "Hasta cinco proyectos públicos que piden aparecer y comparten temas con este."},
		"GET /api/v1/user/activity": {Tag: tCommunity, Summary: "Actividad de lo que sigues", Perm: authz.UserRead, List: true, Resp: followedItemJSON{},
			Query: paged(
				Param{Name: "source", In: "query", Type: "string", Enum: []string{"followed", "watched"}, Desc: "`followed`: cuentas, organizaciones y temas que sigues; `watched`: proyectos que observas. Sin él, todo."},
				Param{Name: "who", In: "query", Type: "string", Desc: "Solo lo de una cuenta que sigues."},
				Param{Name: "kind", In: "query", Type: "string", Enum: []string{"person", "agent"}, Desc: "Solo cambios de personas o de agentes."},
				Param{Name: "type", In: "query", Type: "string", Enum: []string{"work", "release", "announcement", "new_project", "star", "fact"}, Desc: "Solo renglones de esa clase; `star` incluye `stars`."}),
			Desc: "Lo mismo que la página Actividad: los últimos 60 días, lo más reciente primero, solo de proyectos que quien llama puede leer. Los hechos fuera del código salen solo de los proyectos donde es miembro."},
		"GET /api/v1/user/topics":            {Tag: tCommunity, Summary: "Temas que sigues", Perm: authz.UserCommunity, List: true, Resp: followedTopicJSON{}, Query: paged()},
		"PUT /api/v1/user/topics/{topic}":    {Tag: tCommunity, Summary: "Seguir un tema", Perm: authz.UserCommunity, Resp: followedTopicJSON{}, Desc: "Sus proyectos públicos nuevos aparecen en Actividad. Hasta 50 temas."},
		"DELETE /api/v1/user/topics/{topic}": {Tag: tCommunity, Summary: "Dejar de seguir un tema", Perm: authz.UserCommunity, Resp: followedTopicJSON{}},
		"GET /api/v1/collections": {Tag: tCommunity, Summary: "Colecciones", Public: true, List: true, Resp: collectionJSON{}, Query: paged(),
			Desc: "Listas de proyectos públicos elegidas a mano."},
		"GET /api/v1/collections/{slug}": {Tag: tCommunity, Summary: "Una colección y sus proyectos", Public: true, Resp: collectionJSON{}},
		"GET /api/v1/starters": {Tag: tCommunity, Summary: "Issues para empezar", Public: true, List: true, Resp: starterJSON{},
			Query: paged(
				Param{Name: "para", In: "query", Type: "string", Enum: []string{"personas", "agentes"}, Desc: "Quién las va a tomar; un agente ve por defecto las de agentes."},
				Param{Name: "proyecto", In: "query", Type: "string", Desc: "`organización/proyecto`: solo las de ese proyecto, también si es privado y puedes leerlo."},
				Param{Name: "lenguaje", In: "query", Type: "string", Desc: "Por ejemplo `Go`."},
				Param{Name: "organizacion", In: "query", Type: "string", Desc: "Nombre corto: solo las de los proyectos públicos de esa organización."},
				Param{Name: "donde", In: "query", Type: "string", Enum: []string{"todo"}, Desc: "Con token, `todo` suma las de los proyectos internos y privados que puede leer."}),
			Desc: "Issues abiertas, sin asignar y sin propuesta que las cierre, de proyectos públicos que piden aparecer (o de uno, con `proyecto`), con la etiqueta «buen primer cambio» o «apto para agentes». Para marcar una basta con ponerle la etiqueta."},
		"GET /api/v1/topics": {Tag: tCommunity, Summary: "Temas", Public: true, List: true, Resp: topicJSON{}, Query: paged(),
			Desc: "Los temas de los proyectos que aparecen en el inicio: primero los que tienen cambios en verde esta semana en más organizaciones distintas."},
	} {
		docs[k] = v
	}
}
