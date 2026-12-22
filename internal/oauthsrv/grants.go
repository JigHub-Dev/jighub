package oauthsrv

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// GrantRow es una aplicación que una persona autorizó, con lo que hace falta para mostrarla.
type GrantRow = store.ListOAuthGrantsOfUserRow

// GrantsOf lista las autorizaciones vivas de quien pide.
func (s *Service) GrantsOf(ctx context.Context, c accounts.Caller) ([]GrantRow, error) {
	if c.Actor.IsAnonymous() || !c.Actor.IsHuman() || c.Actor.Token != nil {
		return nil, &accounts.Error{Kind: accounts.KindForbidden, Msg: "Solo una persona con sesión ve sus aplicaciones autorizadas."}
	}
	return s.q.ListOAuthGrantsOfUser(ctx, c.Actor.ID)
}

// RevokeGrant retira una autorización: sus tokens dejan de valer ya. Es de la persona que la dio; nadie más la ve.
func (s *Service) RevokeGrant(ctx context.Context, c accounts.Caller, id uuid.UUID) error {
	if c.Actor.IsAnonymous() || !c.Actor.IsHuman() || c.Actor.Token != nil {
		return &accounts.Error{Kind: accounts.KindForbidden, Msg: "Solo una persona con sesión retira una autorización."}
	}
	g, err := s.q.GetOAuthGrant(ctx, id)
	if err != nil || g.UserID != c.Actor.ID || g.Jkt != "" { // las de máquinas se cierran en «Máquinas» (RevokeMachine)
		return &accounts.Error{Kind: accounts.KindNotFound, Msg: "Esa autorización no existe."}
	}
	app, err := s.q.GetOAuthApp(ctx, g.AppID)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(q *store.Queries) error {
		n, err := q.RevokeOAuthGrant(ctx, store.RevokeOAuthGrantParams{ID: id, RevokedBy: &c.Actor.ID, RevokedReason: "retirada por la persona"})
		if err != nil {
			return err
		}
		if n == 0 {
			return &accounts.Error{Kind: accounts.KindNotFound, Msg: "Esa autorización ya estaba retirada."}
		}
		if err := q.RevokeOAuthTokensOfGrant(ctx, id); err != nil {
			return err
		}
		return s.auditGrant(ctx, q, audit.OAuthGrantRevoked, c.Actor.ID, app, g, c.IP)
	})
}

// ---- política de la organización ----

// OrgPolicy es lo que la organización decidió sobre las aplicaciones de terceros.
type OrgPolicy struct {
	RequireApproval bool
	Approved        []store.OauthOrgApp
	Requests        []store.ListOAuthOrgRequestsRow // pendientes: las pidió alguien de la organización
}

// OrgPolicyOf lee la política de una organización. Solo quien puede cambiar los ajustes de la organización.
func (s *Service) OrgPolicyOf(ctx context.Context, c accounts.Caller, org uuid.UUID) (OrgPolicy, error) {
	var p OrgPolicy
	if err := s.authorizeOwner(ctx, c, Owner{OrgID: org}); err != nil {
		return p, err
	}
	st, err := s.q.GetOAuthOrgSettings(ctx, org)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return p, err
	}
	p.RequireApproval = err == nil && st.RequireApproval
	if p.Approved, err = s.q.ListOAuthOrgApps(ctx, org); err != nil {
		return p, err
	}
	p.Requests, err = s.q.ListOAuthOrgRequests(ctx, org)
	return p, err
}

// SetRequireApproval exige (o deja de exigir) que un dueño apruebe las aplicaciones de terceros para tocar lo de la organización.
// Al exigirlo, lo que ya estaba autorizado deja de valer en esta organización hasta que se apruebe la aplicación.
func (s *Service) SetRequireApproval(ctx context.Context, c accounts.Caller, org uuid.UUID, on bool) error {
	if err := s.authorizeOwner(ctx, c, Owner{OrgID: org}); err != nil {
		return err
	}
	return s.tx(ctx, func(q *store.Queries) error {
		if err := q.SetOAuthOrgApproval(ctx, store.SetOAuthOrgApprovalParams{OrgID: org, RequireApproval: on, UpdatedBy: &c.Actor.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.OAuthOrgPolicy, ResourceKind: "organization", ResourceID: org.String(), IP: c.IP,
			Detail: map[string]any{"exigir_aprobación": on}}.By(c.Actor))
	})
}

// ApproveForOrg pone en la lista permitida de la organización a una aplicación, por su identificador de cliente (el que le da su
// autora). Las aplicaciones de la propia organización no hace falta aprobarlas.
func (s *Service) ApproveForOrg(ctx context.Context, c accounts.Caller, org uuid.UUID, clientID string) error {
	if err := s.authorizeOwner(ctx, c, Owner{OrgID: org}); err != nil {
		return err
	}
	clientID = strings.TrimSpace(clientID)
	app, err := s.q.GetOAuthAppByClientID(ctx, clientID)
	if err != nil {
		return bad("No hay ninguna aplicación con ese identificador de cliente. Pídeselo a quien la hizo: empieza por «" + PrefixClient + "».")
	}
	if app.OwnerOrgID != nil && *app.OwnerOrgID == org {
		// Lo único que la propia organización puede necesitar es deshacer un «quitar».
		return s.txDir(ctx, func(ctx context.Context, q *store.Queries) error {
			tag, err := s.raw().Exec(ctx, `DELETE FROM app_installations WHERE org_id = $1 AND app_id = $2 AND removed_at IS NOT NULL`, org, app.ID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return bad("Esa aplicación es de esta organización: no necesita aprobación.")
			}
			return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.OAuthOrgAppApproved, ResourceKind: "oauth_app", ResourceID: app.ID.String(), IP: c.IP,
				Detail: map[string]any{"aplicación": app.Name, "cliente": app.ClientID}}.By(c.Actor))
		})
	}
	return s.txDir(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.ApproveOAuthOrgApp(ctx, store.ApproveOAuthOrgAppParams{OrgID: org, AppID: app.ID, ApprovedBy: &c.Actor.ID, AppName: app.Name, ClientID: app.ClientID, Scopes: app.Scopes}); err != nil {
			return err
		}
		// Aprobar deshace un «quitar»: la instalación retirada se borra (una vigente se queda con su techo).
		if _, err := s.raw().Exec(ctx, `DELETE FROM app_installations WHERE org_id = $1 AND app_id = $2 AND removed_at IS NOT NULL`, org, app.ID); err != nil {
			return err
		}
		if _, err := q.DeleteOAuthOrgRequests(ctx, store.DeleteOAuthOrgRequestsParams{OrgID: org, AppID: app.ID}); err != nil {
			return err
		}
		if err := q.CloseAppRequestNotices(ctx, notify.AppRequestSubject(org, app.ID)); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.OAuthOrgAppApproved, ResourceKind: "oauth_app", ResourceID: app.ID.String(), IP: c.IP,
			Detail: map[string]any{"aplicación": app.Name, "cliente": app.ClientID}}.By(c.Actor))
	})
}

// RemoveApproval quita una aplicación de la lista permitida: deja de valer en la organización al instante.
func (s *Service) RemoveApproval(ctx context.Context, c accounts.Caller, org, appID uuid.UUID) error {
	if err := s.authorizeOwner(ctx, c, Owner{OrgID: org}); err != nil {
		return err
	}
	return s.txDir(ctx, func(ctx context.Context, q *store.Queries) error {
		n, err := q.UnapproveOAuthOrgApp(ctx, store.UnapproveOAuthOrgAppParams{OrgID: org, AppID: appID})
		if err != nil {
			return err
		}
		if n == 0 {
			return &accounts.Error{Kind: accounts.KindNotFound, Msg: "Esa aplicación no estaba en la lista."}
		}
		// Si estaba instalada, quitarla de la lista no puede dejarla con más que antes (sin su techo): queda quitada.
		if _, err := s.raw().Exec(ctx, `UPDATE app_installations SET removed_at = now(), updated_at = now() WHERE org_id = $1 AND app_id = $2 AND removed_at IS NULL`, org, appID); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.OAuthOrgAppRemoved, ResourceKind: "oauth_app", ResourceID: appID.String(), IP: c.IP}.By(c.Actor))
	})
}
