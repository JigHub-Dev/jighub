package api

import "jighub/internal/authz"

// Documentación OpenAPI de migrar desde otro sitio (migraciones.go).

func init() {
	b := projectGroup + migrationPath
	const who = " La cuenta tiene que poder cambiar los ajustes del proyecto (`project.settings`)."
	const person = " La pide una persona: a un agente se le contesta 403 `needs_person`."
	for k, v := range map[string]opDoc{
		"POST " + b: {Tag: tProys, Summary: "Migrar etiquetas, hitos, issues, versiones y pull requests desde otro sitio", Perm: authz.ProjectSettings, Body: migrationIn{}, Resp: migrationJSON{}, Status: 201,
			Desc: "Trae a un proyecto que ya existe lo que un repositorio de GitHub, GitLab, Gitea, Forgejo o Bitbucket Cloud tiene además del código (el código se sube antes, con `jig push` o `jh subir`). Corre en segundo plano y no duplica al repetirlo. Sin `pieces`, todas las que el origen tiene. Solo orígenes públicos: no admite token (400 `token_not_accepted`); las discusiones y los repositorios privados se migran desde la web. Una a la vez por persona (409 `conflict`)." + who + person},
		"GET " + b + "/{id}": {Tag: tProys, Summary: "Estado de una migración", Perm: authz.ProjectSettings, Resp: migrationJSON{},
			Desc: "Con `id` `latest`, la más reciente del proyecto. Pregunta por ella hasta que `state` sea `done`, `failed` o `canceled`. La ven quien la pidió y quien puede crear proyectos en la organización. `notes` trae hasta 50 de las cosas que quedaron sin traer o sin enlazar." + who},
		"DELETE " + b + "/{id}": {Tag: tProys, Summary: "Cancelar una migración", Perm: authz.ProjectSettings, Resp: migrationJSON{},
			Desc: "Lo ya traído se queda. 409 si ya terminó." + who + person},
		"POST " + b + "/{id}/resume": {Tag: tProys, Summary: "Reanudar una migración que falló", Perm: authz.ProjectSettings, Resp: migrationJSON{},
			Desc: "Sigue donde se quedó. Si la primera vez llevaba token, ya se borró: esa se reanuda desde la web." + who + person},
	} {
		docs[k] = v
	}
}
