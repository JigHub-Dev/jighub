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
)

var membershipActions = []string{audit.TeamJoined, audit.TeamLeft, audit.OrgRemoved}

// MembershipText es el aviso de una de esas líneas. Solo lleva nombres cortos: el nombre visible de un equipo o de una
// organización lo escribe quien la administra. Título vacío: no avisa.
func MembershipText(action, actor string, detail map[string]any) (title, body, href string) {
	text := func(k string) string { s, _ := detail[k].(string); return s }
	org, team := text("organización"), text("equipo")
	if org == "" {
		return "", "", ""
	}
	who := "Alguien"
	if actor != "" {
		who = "@" + actor
	}
	switch action {
	case audit.TeamJoined:
		if team == "" {
			return "", "", ""
		}
		return "Te sumaron a un equipo", who + " te sumó al equipo " + org + "/" + team + ". Tienes lo que el equipo da.",
			"/orgs/" + org + "/equipos/" + team
	case audit.TeamLeft:
		if team == "" {
			return "", "", ""
		}
		return "Te quitaron de un equipo", who + " te quitó del equipo " + org + "/" + team + ". Ya no tienes lo que daba.", "/orgs/" + org
	case audit.OrgRemoved: // sin decir quién: igual que el aviso de seguridad de la salida
		if ext, _ := detail["externo"].(bool); ext {
			return "Ahora eres colaborador externo", "Ya no eres miembro de la organización " + org + ". Conservas el acceso que tenías a sus proyectos.", "/orgs"
		}
		return "Ya no eres de una organización", "Te sacaron de la organización " + org + ". Lo público lo sigues viendo como cualquiera.", "/orgs"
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
		title, body, href := MembershipText(r.Action, r.ActorHandle, detail)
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
