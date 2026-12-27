package audit

import (
	"context"
	"net/url"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// OrgWebhookNotice: a cada persona dueña menos quien lo hizo, cuando se crea, cambia o borra un webhook de su organización
// (webhooks/aviso_org.go); de ahí sale su aviso.
const OrgWebhookNotice = "account.org_webhook.changed"

// OrgWebhookReview avisa de que quien creó webhooks de una organización dejó de ser dueña o salió: siguen entregando y las
// demás dueñas deciden si se quedan.
const OrgWebhookReview = "account.org_webhook.review"

// WebhookRedelivered: un agente reenvió una entrega de un webhook de organización.
const WebhookRedelivered = "webhook.delivery.redelivered"

// TellOrgOwners escribe una línea de aviso de seguridad por cada persona dueña activa de la organización, menos skip.
func TellOrgOwners(ctx context.Context, q store.Querier, org, skip uuid.UUID, action string, detail map[string]any) error {
	o, err := q.GetOrg(ctx, org)
	if err != nil {
		return err
	}
	detail["organización"] = o.Slug // idioma: no, dato del webhook
	members, err := q.ListOrgMembers(ctx, org)
	if err != nil {
		return err
	}
	for _, m := range members {
		if m.Role != string(authz.RoleOwner) || m.Kind != "person" || m.DisabledAt.Valid || m.UserID == skip {
			continue
		}
		if err := Write(ctx, q, Event{Action: action, ResourceKind: "user", ResourceID: m.Handle, Detail: detail}); err != nil {
			return err
		}
	}
	return nil
}

// Destination es la máquina de destino de una dirección: ni ruta, ni consulta, ni usuario.
func Destination(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return "(desconocida)"
	}
	return u.Host
}
