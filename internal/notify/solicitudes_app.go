package notify

import (
	"context"

	"github.com/google/uuid"
)

// KindAppRequest: alguien pide que un dueño apruebe una aplicación de terceros en su organización. Va a los dueños.
const KindAppRequest Kind = "solicitud-app"

// AppRequestSubject identifica en los avisos las solicitudes de una aplicación en una organización, para cerrarlos al resolverlas.
func AppRequestSubject(org, app uuid.UUID) string {
	return "solicitud-app:" + org.String() + ":" + app.String()
}

// PublishAppRequests avisa a los dueños de las solicitudes que aún no se avisaron y devuelve cuántas fueron. Cada solicitud
// tiene su clave de evento: ni reintentar ni otra vuelta del trabajo la repiten. Cruza organizaciones: va en mantenimiento.
func (h *Hub) PublishAppRequests(ctx context.Context) (int, error) {
	rows, err := h.q.ListUnnotifiedAppRequests(ctx, 200)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, r := range rows {
		members, err := h.q.ListOrgMemberIDs(ctx, r.OrgID)
		if err != nil {
			return sent, err
		}
		var owners []uuid.UUID
		for _, m := range members {
			if m.Role == "owner" {
				owners = append(owners, m.UserID)
			}
		}
		fresh, err := h.PublishFrom(ctx, r.UserID, Event{Kind: KindAppRequest, Targets: owners, Except: []uuid.UUID{r.UserID}, Key: r.DedupeKey,
			Subject: AppRequestSubject(r.OrgID, r.AppID),
			Title:   "@" + r.Handle + " pide aprobar la aplicación «" + r.AppName + "» en " + r.OrgSlug, // idioma: no
			Body:    "Apruébala o descarta la solicitud en las aplicaciones de la organización.",        // idioma: no
			Href:    "/orgs/" + r.OrgSlug + "/aplicaciones"})
		if err != nil {
			return sent, err
		}
		if fresh {
			sent++
		}
	}
	return sent, nil
}
