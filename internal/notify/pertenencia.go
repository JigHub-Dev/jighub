package notify

// Avisos de pertenencia: te sumaron a un equipo, te quitaron de él o te sacaron de la organización. Salen de la auditoría,
// así que no dependen de por dónde se hizo (web, API, jh, en lote). Son avisos corrientes, sin correo si no se encendieron los
// inmediatos: el de seguridad solo sale cuando se perdió una credencial (accessCutText).

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/textos"
)

var membershipActions = []string{audit.TeamJoined, audit.TeamLeft, audit.OrgRemoved}

// MembershipText es el aviso de una de esas líneas. Solo lleva nombres cortos: el nombre visible de un equipo o de una
// organización lo escribe quien la administra. Título vacío: no avisa.
func MembershipText(ctx context.Context, action, actor string, detail map[string]any) (title, body, href string) {
	text := func(k string) string { s, _ := detail[k].(string); return s }
	org, team := text("organización"), text("equipo") // idioma: no (claves del detalle)
	if org == "" {
		return "", "", ""
	}
	who := textos.EnjambreParteAlguien.T(ctx)
	if actor != "" {
		who = "@" + actor
	}
	switch action {
	case audit.TeamJoined:
		if team == "" {
			return "", "", ""
		}
		return textos.EnjambreParteSumaronTitulo.T(ctx), textos.EnjambreParteSumaronCuerpo.T(ctx, who, org+"/"+team),
			"/orgs/" + org + "/equipos/" + team
	case audit.TeamLeft:
		if team == "" {
			return "", "", ""
		}
		return textos.EnjambreParteQuitaronTitulo.T(ctx), textos.EnjambreParteQuitaronCuerpo.T(ctx, who, org+"/"+team), "/orgs/" + org
	case audit.OrgRemoved: // sin decir quién: igual que el aviso de seguridad de la salida
		if ext, _ := detail["externo"].(bool); ext {
			return textos.EnjambreParteExternoTitulo.T(ctx), textos.EnjambreParteExternoCuerpo.T(ctx, org), "/orgs"
		}
		return textos.EnjambreParteFueraTitulo.T(ctx), textos.EnjambreParteFueraCuerpo.T(ctx, org), "/orgs"
	}
	return "", "", ""
}

// PublishMembership avisa de lo que aún no se dijo y devuelve cuántos avisos salieron. Idempotente. Lee la auditoría sin
// organización: va en mantenimiento, como PublishSecurity.
func (h *Hub) PublishMembership(ctx context.Context) (int, error) {
	rows, err := h.q.ListPendingMembershipNotices(ctx, store.ListPendingMembershipNoticesParams{Actions: membershipActions, MaxRows: 200})
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, r := range rows {
		var detail map[string]any
		_ = json.Unmarshal(r.Detail, &detail)
		title, body, href := MembershipText(conIdiomaDe(ctx, h.q, r.UserID), r.Action, r.ActorHandle, detail)
		if title == "" {
			continue
		}
		id := strconv.FormatInt(r.ID, 10)
		data := map[string]any{"at": r.At.Time}
		if r.ActorHandle != "" && r.Action != audit.OrgRemoved {
			data["por"] = r.ActorHandle // para denunciar o bloquear desde el aviso
		}
		fresh, err := h.Publish(ctx, Event{Kind: KindAccess, Targets: []uuid.UUID{r.UserID}, Title: title, Body: body, Href: href, Data: data,
			Subject: "acceso pertenencia:" + id, Key: "pertenencia:" + id})
		if err != nil {
			return sent, err
		}
		if fresh {
			sent++
		}
	}
	return sent, nil
}
