package webhooks

import (
	"context"
	"log/slog"
	"slices"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// noticeOrg avisa a las personas dueñas, menos a quien lo hace, de que un webhook de toda la organización se creó, cambió o
// borró. Vive en el servicio para que ningún camino (API, web u otro) se lo salte; quién lo hace sale del contexto. Los de
// proyecto no avisan. Un fallo al avisar no deshace lo ya guardado.
func (s *Service) noticeOrg(ctx context.Context, w store.Webhook, change string) {
	if w.ProjectID != nil {
		return
	}
	ctx, cancel := audit.Detach(ctx)
	defer cancel()
	who, _ := authz.ActorFrom(ctx)
	detail := map[string]any{"por": who.Handle, "cambio": change, "host_destino": audit.Destination(w.Url)}
	if err := audit.TellOrgOwners(ctx, s.q, w.OrgID, who.ID, audit.OrgWebhookNotice, detail); err != nil {
		slog.ErrorContext(ctx, "webhooks: aviso a las dueñas de la organización", "error", err)
	}
}

// edited dice si una edición cambió algo: guardar el formulario sin tocar nada no avisa.
func edited(old, cur store.Webhook) bool {
	return old.Name != cur.Name || old.Url != cur.Url || old.Format != cur.Format || old.BodyTemplate != cur.BodyTemplate ||
		old.TelegramChat != cur.TelegramChat || !slices.Equal(old.Events, cur.Events) || !slices.Equal(old.Labels, cur.Labels)
}
