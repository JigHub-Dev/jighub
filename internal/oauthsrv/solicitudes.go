package oauthsrv

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Solicitudes de aprobación: cuando una organización exige que un dueño apruebe las aplicaciones de terceros, quien
// pertenece a ella la pide desde la pantalla de consentimiento y los dueños la ven en Organización → Aplicaciones.

// RequestApproval pide a los dueños de una organización que aprueben la aplicación. Solo quien pertenece a la organización
// y solo si hoy la política la deja fuera. Pedirla dos veces no cambia nada.
func (s *Service) RequestApproval(ctx context.Context, c accounts.Caller, org uuid.UUID, app store.OauthApp) error {
	choices, err := s.OrgChoices(ctx, c.Actor, app)
	if err != nil {
		return err
	}
	blocked := false
	for _, o := range choices {
		blocked = blocked || (o.ID == org && o.Blocked)
	}
	if !blocked {
		return &accounts.Error{Kind: accounts.KindNotFound, Msg: "Esa organización no está esperando que aprueben esta aplicación."}
	}
	return s.tx(ctx, func(q *store.Queries) error {
		n, err := q.CreateOAuthOrgRequest(ctx, store.CreateOAuthOrgRequestParams{OrgID: org, AppID: app.ID, UserID: c.Actor.ID})
		if err != nil || n == 0 {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.OAuthOrgAppRequested, ResourceKind: "oauth_app", ResourceID: app.ID.String(), IP: c.IP,
			Detail: map[string]any{"aplicación": app.Name, "cliente": app.ClientID}}.By(c.Actor))
	})
}

// RequestedOrgs son las organizaciones a las que la persona ya pidió aprobar la aplicación.
func (s *Service) RequestedOrgs(ctx context.Context, user, app uuid.UUID) (map[uuid.UUID]bool, error) {
	ids, err := s.q.ListOAuthOrgRequestedByUser(ctx, store.ListOAuthOrgRequestedByUserParams{UserID: user, AppID: app})
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// DismissRequest descarta las solicitudes de una aplicación sin aprobarla. Solo dueños. Se puede volver a pedir.
func (s *Service) DismissRequest(ctx context.Context, c accounts.Caller, org, appID uuid.UUID) error {
	if err := s.authorizeOwner(ctx, c, Owner{OrgID: org}); err != nil {
		return err
	}
	return s.tx(ctx, func(q *store.Queries) error {
		n, err := q.DeleteOAuthOrgRequests(ctx, store.DeleteOAuthOrgRequestsParams{OrgID: org, AppID: appID})
		if err != nil {
			return err
		}
		if n == 0 {
			return &accounts.Error{Kind: accounts.KindNotFound, Msg: "Esa solicitud ya no está."}
		}
		if err := q.CloseAppRequestNotices(ctx, notify.AppRequestSubject(org, appID)); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.OAuthOrgRequestDismissed, ResourceKind: "oauth_app", ResourceID: appID.String(), IP: c.IP}.By(c.Actor))
	})
}
