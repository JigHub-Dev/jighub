package webhooks

// Lo que se para solo se dice (docs/WEBHOOKS.md): un webhook que se pausa por fallos y el envío a un git de fuera que deja de
// enviar. A las personas, en la bandeja; fuera, con `webhook.paused` y `push_mirror.paused` a los demás webhooks del proyecto
// y en GET …/events. Ninguno de los dos lleva nombres, direcciones ni textos de nadie: un identificador y un motivo fijo.

import (
	"context"
	"log/slog"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Motivos de `data.reason` de webhook.paused.
const (
	PausedFailures = "failures" // agotó los reintentos demasiadas veces seguidas
	PausedGone     = "gone"     // el destino respondió 410
	PausedAddress  = "address"  // la dirección ya no vale con la política de la instalación
)

const (
	pausedGoneMsg    = "El destino respondió 410 (ya no existe)."                       // idioma: no (se guarda y lo lee la API)
	pausedAddressMsg = "La dirección no es válida con la política de esta instalación." // idioma: no (se guarda y lo lee la API)
)

func pauseCode(reason string) string {
	switch reason {
	case pausedGoneMsg:
		return PausedGone
	case pausedAddressMsg:
		return PausedAddress
	}
	return PausedFailures
}

// tellPaused deja el aviso en la bandeja de quien puede arreglarlo y lo cuenta fuera. w va como estaba antes de la pausa.
func (s *Service) tellPaused(ctx context.Context, w store.Webhook, failures int32, reason string) {
	if w.PausedAt.Valid {
		return
	}
	s.inboxPaused(ctx, w, reason)
	if s.OnPaused != nil {
		s.OnPaused(ctx, w, pauseCode(reason), int(failures))
	}
}

func (s *Service) inboxPaused(ctx context.Context, w store.Webhook, reason string) {
	org, err := s.q.OrgByID(ctx, w.OrgID)
	if err != nil {
		slog.Warn("webhooks: no se pudo avisar de la pausa", "webhook", w.ID, "error", err)
		return
	}
	var p *store.Project
	href := "/orgs/" + org.Slug + "/webhooks/" + w.ID.String()
	if w.ProjectID != nil {
		full, err := s.q.ProjectByID(ctx, *w.ProjectID)
		if err != nil {
			slog.Warn("webhooks: no se pudo avisar de la pausa", "webhook", w.ID, "error", err)
			return
		}
		p, href = &full, "/"+org.Slug+"/"+full.Slug+"/ajustes/webhooks/"+w.ID.String()
	}
	to, err := notify.IntegrationOwners(ctx, s.q, authz.New(s.q), w.OrgID, p, w.CreatedBy)
	if err != nil {
		slog.Warn("webhooks: no se pudo saber a quién avisar de la pausa", "webhook", w.ID, "error", err)
	}
	for _, user := range to {
		lang, body := ctx, reason // el aviso va en el idioma de quien lo recibe
		if u, err := s.q.GetUser(ctx, user); err == nil {
			lang = idioma.Con(ctx, u.Language)
		}
		switch reason {
		case pausedGoneMsg:
			body = textos.EnjambreParteDestinoYaNoExiste.T(lang)
		case pausedAddressMsg:
			body = textos.EnjambreParteDireccionNoValida.T(lang)
		}
		if _, err := s.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: user, ProjectID: w.ProjectID, Kind: "webhook-pausado", Urgency: "inmediata",
			Subject: "webhook:" + w.ID.String(), Title: textos.EnjambreParteWebhookPausado.T(lang, w.Name), Body: body, Href: href, Detail: []byte("{}")}); err != nil {
			slog.Warn("webhooks: no se pudo avisar de la pausa", "webhook", w.ID, "error", err)
		}
	}
}

// WebhookPaused es Service.OnPaused: el aviso de fuera. Los de organización no tienen proyecto y solo avisan en la bandeja.
func (b Bridge) WebhookPaused(ctx context.Context, w store.Webhook, code string, failures int) {
	if w.ProjectID == nil {
		return
	}
	ctx, cancel := detached(ctx)
	defer cancel()
	org, p, ok := b.project(ctx, *w.ProjectID)
	if !ok {
		return
	}
	ctx = rls.WithOrg(ctx, org.ID)
	ev := Event{Org: org, Project: p, Type: WebhookPaused, Data: map[string]any{
		"id": w.ID.String(), "reason": code, "failures": failures, "url": b.S.ProjectURL(org, p, "/ajustes/webhooks/"+w.ID.String()),
	}}
	b.record(ctx, ev, nil, 0)
	b.S.Emit(ctx, ev)
}

// PushMirrorPaused es onboarding.Service.OnPushPaused: el proyecto dejó de enviarse a su git de fuera.
func (b Bridge) PushMirrorPaused(ctx context.Context, project store.Project, reason string) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, p, ok := b.project(ctx, project.ID)
	if !ok {
		return
	}
	ctx = rls.WithOrg(ctx, org.ID)
	ev := Event{Org: org, Project: p, Type: PushMirrorPaused, Data: map[string]any{"reason": reason, "url": b.S.ProjectURL(org, p, "/ajustes/envio")}}
	b.record(ctx, ev, nil, 0)
	b.S.Emit(ctx, ev)
}
