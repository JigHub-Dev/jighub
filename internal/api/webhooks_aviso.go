package api

import (
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/webhooks"
)

// hookChanged anota un webhook creado o cambiado. Si es de la organización, la línea lleva la máquina de destino (ni ruta, ni
// consulta, ni usuario; en Telegram, ni token ni chat). El aviso a las dueñas lo manda el servicio de webhooks.
func (a *API) hookChanged(r *http.Request, c caller, at hookAt, action string, h webhooks.Hook) {
	if at.proj != nil {
		a.auditHook(r, c, at, action, h.ID.String())
		return
	}
	oid := at.org.ID
	a.au.Log(r.Context(), audit.Event{OrgID: &oid, Action: action, ResourceKind: "webhook", ResourceID: h.ID.String(), IP: c.ip,
		Detail: map[string]any{"host_destino": audit.Destination(h.URL), "formato": h.Format}}.By(c.actor))
}
