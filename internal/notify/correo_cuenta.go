package notify

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
)

// subjectEmail marca el aviso de un cambio de correo: en «Avisos» sale como los demás de seguridad, pero sus correos van
// aparte (RecordEmailChange), porque tienen que llegar también a la dirección que deja de ser la de la cuenta.
const subjectEmail = "correo"

// RecordEmailChange anota en la auditoría una petición o un cambio de dirección de correo (ev trae acción, actor y detalle) y
// deja encolado el aviso para cada dirección distinta de addresses. Va dentro de la transacción del cambio.
func RecordEmailChange(ctx context.Context, q store.Querier, ev audit.Event, user uuid.UUID, handle string, addresses ...string) error {
	ev.ResourceKind, ev.ResourceID = "user", handle
	if err := audit.Write(ctx, q, ev); err != nil {
		return err
	}
	u, err := q.GetUser(ctx, user)
	if err != nil {
		return err
	}
	title, body, href := SecurityText(idioma.Con(ctx, u.Language), ev.Action, handle, ev.IP, ev.Detail)
	seen := map[string]bool{}
	for _, a := range addresses {
		k := strings.ToLower(a)
		if a == "" || seen[k] {
			continue
		}
		seen[k] = true
		if err := q.InsertSecurityMail(ctx, store.InsertSecurityMailParams{UserID: user, Address: a, Subject: title, Body: body, Href: href}); err != nil {
			return err
		}
	}
	return nil
}

// PurgeSecurityMails borra los correos de seguridad y las direcciones anteriores de hace más de una semana: llevan
// direcciones y ya no sirven.
func (h *Hub) PurgeSecurityMails(ctx context.Context) error {
	if err := h.q.PurgeFormerSecurityAddresses(ctx); err != nil {
		return err
	}
	if err := h.q.PurgeMailRetries(ctx); err != nil {
		return err
	}
	return h.q.PurgeSecurityMails(ctx)
}

// MaskEmail deja reconocer una dirección sin copiarla entera en la auditoría: «a***@ejemplo.test».
func MaskEmail(a string) string {
	local, domain, ok := strings.Cut(a, "@")
	if !ok || local == "" {
		return ""
	}
	return string([]rune(local)[:1]) + "***@" + domain
}
