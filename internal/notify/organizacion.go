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
	"jighub/internal/textos"
)

var orgSensitiveActions = []string{
	audit.MemberAdded, audit.MemberRole, audit.OrgStrongAuthOff, audit.OrgMemberDomainOff, audit.OrgSessionLimitOff, audit.OrgMailDomainOff, audit.SSONotRequired, audit.SSOConnectionCreated,
	audit.SSOConnectionUpdated, audit.SSOConnectionDeactivated, audit.SSOConnectionDeleted, audit.OrgNetworksChanged,
	audit.OrgNetworksRemovedByAdmin, audit.OrgRulesChanged, audit.OAuthOrgPolicy, audit.ScimTokenCreated, audit.AppInstalled,
}

// OrgChangeText es el aviso de un cambio sensible: título y qué pasó. Título vacío: ese hecho no avisa.
func OrgChangeText(ctx context.Context, action, resourceID, actor string, detail map[string]any) (title, what string) {
	// Sin actor lo hizo la línea de comandos o el sistema.
	who := textos.EnjambreParteDesdeServidor.T(ctx)
	if actor != "" {
		who = "@" + actor
	}
	text := func(k string) string { s, _ := detail[k].(string); return s }
	switch action {
	case audit.MemberAdded, audit.MemberRole:
		title = textos.EnjambreParteOrgTDueno.T(ctx)
		switch {
		case text("propuesto") == "owner" && text("después") != "owner" && text("rol") != "owner": // idioma: no (claves del detalle)
			what = textos.EnjambreParteOrgPropusoDueno.T(ctx, who, resourceID)
		case text("antes") == "owner" && text("después") != "owner": // idioma: no (claves del detalle)
			what = textos.EnjambreParteOrgQuitoDueno.T(ctx, who, resourceID)
		case text("rol") == "owner" || text("después") == "owner": // idioma: no (claves del detalle)
			what = textos.EnjambreParteOrgHizoDueno.T(ctx, who, resourceID)
		default:
			return "", ""
		}
	case audit.OrgStrongAuthOff:
		title, what = textos.EnjambreParteOrgTDosPasos.T(ctx), textos.EnjambreParteOrgApagoDosPasos.T(ctx, who)
	case audit.OrgMemberDomainOff:
		title, what = textos.EnjambreParteOrgTDominio.T(ctx), textos.EnjambreParteOrgApagoDominio.T(ctx, who)
	case audit.OrgSessionLimitOff:
		title, what = textos.EnjambreParteOrgTSesion.T(ctx), textos.EnjambreParteOrgQuitoSesion.T(ctx, who)
	case audit.OrgMailDomainOff:
		title, what = textos.EnjambreParteOrgTCorreo.T(ctx), textos.EnjambreParteOrgApagoCorreo.T(ctx, who)
	case audit.SSONotRequired:
		title, what = textos.EnjambreParteOrgTSSONo.T(ctx), textos.EnjambreParteOrgDejoSSO.T(ctx, who)
	case audit.SSOConnectionCreated:
		title, what = textos.EnjambreParteOrgTSSO.T(ctx), textos.EnjambreParteOrgCreoSSO.T(ctx, who)
	case audit.SSOConnectionUpdated:
		title, what = textos.EnjambreParteOrgTSSO.T(ctx), textos.EnjambreParteOrgCambioSSO.T(ctx, who)
	case audit.SSOConnectionDeactivated:
		title, what = textos.EnjambreParteOrgTSSO.T(ctx), textos.EnjambreParteOrgDesactivoSSO.T(ctx, who)
	case audit.SSOConnectionDeleted:
		title, what = textos.EnjambreParteOrgTSSO.T(ctx), textos.EnjambreParteOrgBorroSSO.T(ctx, who)
	case audit.OrgNetworksChanged:
		title, what = textos.EnjambreParteOrgTRedes.T(ctx), textos.EnjambreParteOrgCambioRedes.T(ctx, who)
	case audit.OrgNetworksRemovedByAdmin:
		title, what = textos.EnjambreParteOrgTRedesAdmin.T(ctx), textos.EnjambreParteOrgQuitoRedesAdmin.T(ctx)
	case audit.OrgRulesChanged:
		title, what = textos.EnjambreParteOrgTReglas.T(ctx), textos.EnjambreParteOrgCambioReglas.T(ctx, who)
	case audit.OAuthOrgPolicy:
		title, what = textos.EnjambreParteOrgTApps.T(ctx), textos.EnjambreParteOrgCambioApps.T(ctx, who)
		if on, ok := detail["exigir_aprobación"].(bool); ok && !on { // idioma: no (claves del detalle)
			what = textos.EnjambreParteOrgDejoApps.T(ctx, who)
		}
	case audit.ScimTokenCreated:
		title, what = textos.EnjambreParteOrgTScim.T(ctx), textos.EnjambreParteOrgCreoScim.T(ctx, who)
	case audit.AppInstalled:
		title = textos.EnjambreParteOrgTApp.T(ctx)
		what = textos.EnjambreParteOrgInstaloApp.T(ctx, who)
		if n := text("aplicación"); n != "" { // idioma: no (claves del detalle)
			what = textos.EnjambreParteOrgInstaloAppNombre.T(ctx, who, n)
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
		lang := conIdiomaDe(ctx, h.q, r.UserID)
		title, what := OrgChangeText(lang, r.Action, r.ResourceID, r.ActorHandle, detail)
		if title == "" {
			continue
		}
		fresh, err := h.Publish(ctx, Event{Kind: KindSecurity, Targets: []uuid.UUID{r.UserID}, Title: title,
			Body: textos.EnjambreParteOrgCuerpo.T(lang, what, r.OrgSlug),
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
