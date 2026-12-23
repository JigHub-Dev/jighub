package notify

// Avisos a los dueños de cambios sensibles en su organización: quién manda, cómo se entra, desde dónde y quién más puede
// actuar. Salen de la auditoría, como los de la cuenta (seguridad.go): así ningún camino (web, API, jh, un agente o la
// línea de comandos) se los salta. Los webhooks y los destinos de la auditoría ya avisan por su lado.

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/store"
)

var orgSensitiveActions = []string{
	audit.MemberAdded, audit.MemberRole, audit.OrgStrongAuthOff, audit.OrgMemberDomainOff, audit.OrgSessionLimitOff, audit.OrgMailDomainOff, audit.SSONotRequired, audit.SSOConnectionCreated,
	audit.SSOConnectionUpdated, audit.SSOConnectionDeactivated, audit.SSOConnectionDeleted, audit.OrgNetworksChanged,
	audit.OrgNetworksRemovedByAdmin, audit.OrgRulesChanged, audit.OAuthOrgPolicy, audit.ScimTokenCreated, audit.AppInstalled,
}

// OrgChangeText es el aviso de un cambio sensible: título y qué pasó. Título vacío: ese hecho no avisa.
func OrgChangeText(action, resourceID, actor string, detail map[string]any) (title, what string) {
	// Sin actor lo hizo la línea de comandos o el sistema.
	who := "Desde el servidor se"
	if actor != "" {
		who = "@" + actor
	}
	did := func(verb string) string { return who + " " + verb }
	text := func(k string) string { s, _ := detail[k].(string); return s }
	switch action {
	case audit.MemberAdded, audit.MemberRole:
		title = "Cambió quién es dueño de una organización tuya"
		switch {
		case text("propuesto") == "owner" && text("después") != "owner" && text("rol") != "owner":
			what = did("propuso como dueño a @" + resourceID)
		case text("antes") == "owner" && text("después") != "owner":
			what = did("quitó la propiedad a @" + resourceID)
		case text("rol") == "owner" || text("después") == "owner":
			what = did("hizo dueño a @" + resourceID)
		default:
			return "", ""
		}
	case audit.OrgStrongAuthOff:
		title, what = "Se dejó de exigir dos pasos en una organización tuya", did("apagó la exigencia de dos pasos o passkey")
	case audit.OrgMemberDomainOff:
		title, what = "Se dejó de limitar los miembros por dominio", did("apagó la regla de miembros con correo de tus dominios")
	case audit.OrgSessionLimitOff:
		title, what = "Se quitó el límite de duración de la sesión", did("quitó la duración máxima de la sesión")
	case audit.OrgMailDomainOff:
		title, what = "Los avisos ya pueden salir a cualquier correo", did("apagó la regla de avisos solo a tus dominios verificados")
	case audit.SSONotRequired:
		title, what = "Se dejó de exigir el inicio de sesión único", did("dejó de exigir el inicio de sesión único")
	case audit.SSOConnectionCreated:
		title, what = "Cambió el inicio de sesión único de una organización tuya", did("creó una conexión de inicio de sesión único")
	case audit.SSOConnectionUpdated:
		title, what = "Cambió el inicio de sesión único de una organización tuya", did("cambió la conexión de inicio de sesión único")
	case audit.SSOConnectionDeactivated:
		title, what = "Cambió el inicio de sesión único de una organización tuya", did("desactivó el inicio de sesión único")
	case audit.SSOConnectionDeleted:
		title, what = "Cambió el inicio de sesión único de una organización tuya", did("borró la conexión de inicio de sesión único")
	case audit.OrgNetworksChanged:
		title, what = "Cambiaron las redes permitidas de una organización tuya", did("cambió las redes desde las que se entra")
	case audit.OrgNetworksRemovedByAdmin:
		title, what = "Se quitó el límite de redes de una organización tuya", "La administración de la instalación quitó el límite de redes"
	case audit.OrgRulesChanged:
		title, what = "Cambiaron las reglas de una organización tuya", did("cambió las reglas que se piden a sus proyectos")
	case audit.OAuthOrgPolicy:
		title, what = "Cambió la política de aplicaciones de una organización tuya", did("cambió si las aplicaciones de terceros necesitan aprobación")
		if on, ok := detail["exigir_aprobación"].(bool); ok && !on {
			what = did("dejó de exigir aprobación a las aplicaciones de terceros")
		}
	case audit.ScimTokenCreated:
		title, what = "Se creó un token SCIM en una organización tuya", did("creó un token SCIM, que da de alta y de baja cuentas")
	case audit.AppInstalled:
		title = "Se instaló una aplicación en una organización tuya"
		what = did("instaló una aplicación")
		if n := text("aplicación"); n != "" {
			what = did("instaló la aplicación «" + n + "»")
		}
	}
	return title, what
}

// publishOrgChanges avisa a los dueños de lo que aún no se les dijo. Idempotente; lo llama PublishSecurity.
func (h *Hub) publishOrgChanges(ctx context.Context) (int, error) {
	rows, err := h.q.ListPendingOrgNotices(ctx, store.ListPendingOrgNoticesParams{Actions: orgSensitiveActions, MaxRows: 200})
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, r := range rows {
		var detail map[string]any
		_ = json.Unmarshal(r.Detail, &detail)
		title, what := OrgChangeText(r.Action, r.ResourceID, r.ActorHandle, detail)
		if title == "" {
			continue
		}
		fresh, err := h.Publish(ctx, Event{Kind: KindSecurity, Targets: []uuid.UUID{r.UserID}, Title: title,
			Body: what + " en la organización " + r.OrgSlug + ". Si no lo esperabas, revisa su auditoría.",
			Href: "/orgs/" + r.OrgSlug + "/auditoria", Data: map[string]any{"at": r.At.Time},
			Key: "orgsec:" + strconv.FormatInt(r.ID, 10) + ":" + r.UserID.String()})
		if err != nil {
			return sent, err
		}
		if fresh {
			sent++
		}
	}
	return sent, nil
}
