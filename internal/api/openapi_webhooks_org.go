package api

import "jighub/internal/authz"

// Documentación OpenAPI de los webhooks de organización (webhooks.go): son las rutas de proyecto, así que cada entrada sale
// de la suya y solo cambian el resumen y el permiso.

func init() {
	const who = " Con `org.webhooks` marcado y sin recortar a proyectos: el token personal de quien es dueño de la organización, su sesión de `jh` (90 días desde que se aprobó) o el token de su agente (también por `/mcp`); los de CI y aplicaciones OAuth reciben 403."
	from, to := projectGroup+"/webhooks", "/api/v1/orgs/{org}/webhooks"
	for _, r := range []struct{ method, tail, summary string }{
		{"GET ", "", "Webhooks de la organización"},
		{"POST ", "", "Crear un webhook de la organización"},
		{"POST ", "/template-preview", "Vista previa de una plantilla en la organización"},
		{"GET ", "/{id}", "Un webhook de la organización"},
		{"PATCH ", "/{id}", "Cambiar un webhook de la organización"},
		{"DELETE ", "/{id}", "Borrar un webhook de la organización"},
		{"POST ", "/{id}/rotate-secret", "Rotar el secreto de un webhook de la organización"},
		{"POST ", "/{id}/ping", "Enviar una prueba de un webhook de la organización"},
		{"GET ", "/{id}/deliveries", "Historial de entregas de la organización"},
		{"GET ", "/{id}/deliveries/{delivery}", "Una entrega de la organización"},
		{"POST ", "/{id}/deliveries/{delivery}/redeliver", "Reenviar una entrega de la organización"},
		{"POST ", "/{id}/redeliver-failed", "Reenviar las entregas fallidas de un webhook de la organización"},
	} {
		d := docs[r.method+from+r.tail]
		d.Summary, d.Perm = r.summary, authz.OrgWebhooks
		if d.Desc != "" {
			d.Desc += who
		} else {
			d.Desc = who[1:]
		}
		docs[r.method+to+r.tail] = d
	}
}
