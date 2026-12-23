package tokens

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Tokens de agente que no cumplen SSO o dos pasos (docs/diseno/tokens-con-sso.md, «Los agentes»). Lo que exige la
// organización se mira al emitir y al rotar el token de un agente de organización, no al usarlo: los de antes de encender la
// política siguen entrando. Aquí quien es dueño los ve y les quita el acceso a la suya, sin tocar lo que valen en otras.

// OrgAgentToken es un token de agente que entra en la organización sin haber pasado por lo que exige. Lleva solo lo que la
// organización puede ver: nada de las otras del agente ni del valor del token.
type OrgAgentToken struct {
	ID               uuid.UUID
	Agent, AgentName string
	// Own: el agente es de esta organización. Si es de otra no se dice cuál ni el nombre que le puso al token.
	Own  bool
	Name string
	// Issuer es quien lo emitió, solo si es miembro de la organización.
	Issuer   string
	Created  time.Time
	LastUsed time.Time // cero: sin usar

	BeforeSSO, BeforeStrongAuth, IssuerWithoutFactor bool
	Session                                          bool // autorización OAuth o sesión de jig, no un token
	CI                                               bool // política de identidad de CI
}

// mayCut es el permiso de las dos operaciones: la seguridad de la organización es de quienes son dueñas.
func mayCut(ctx context.Context, az *authz.Authorizer, actor authz.Actor, org uuid.UUID) error {
	if az.Can(ctx, actor, authz.OrgSecurity, authz.OrgRes(org)) {
		return nil
	}
	return &accounts.Error{Kind: accounts.KindForbidden, Msg: "Solo quien es dueño de la organización gestiona su seguridad."}
}

func orgAgentTokens(ctx context.Context, q *store.Queries, org uuid.UUID) ([]OrgAgentToken, error) {
	rows, err := q.ListOrgTokensNotComplying(ctx, org)
	if err != nil {
		return nil, err
	}
	var out []OrgAgentToken
	for _, r := range rows {
		t := OrgAgentToken{ID: r.ID, Agent: r.Handle, AgentName: r.DisplayName, Own: r.Propio, Issuer: r.Emisor,
			Created: r.CreatedAt.Time, Session: r.Kind == "sesion", CI: r.Kind == "ci", BeforeSSO: r.AntesSso, BeforeStrongAuth: r.AntesDosPasos, IssuerWithoutFactor: r.EmisorSinDosPasos}
		if r.Propio {
			t.Name = r.Name
		}
		if r.LastUsedAt.Valid {
			t.LastUsed = r.LastUsedAt.Time
		}
		out = append(out, t)
	}
	return out, nil
}

// OrgNonCompliant lista los tokens de agente que entran en la organización sin cumplir. Sin ninguna política encendida no
// hay ninguno. Es de dueños.
func (s *Service) OrgNonCompliant(ctx context.Context, c accounts.Caller, org store.Organization) ([]OrgAgentToken, error) {
	if err := mayCut(ctx, s.az, c.Actor, org.ID); err != nil {
		return nil, err
	}
	return orgAgentTokens(seeing(ctx, []uuid.UUID{org.ID}), s.q, org.ID)
}

// CutFromOrg quita el acceso a la organización a un token de la lista de OrgNonCompliant o, con only = uuid.Nil, a todos.
// Es definitivo para ese token y los que salgan de él al rotar. En las demás organizaciones sigue valiendo lo mismo; quien
// lleva lista de proyectos pierde los de esta y solo se revoca si no le queda ninguno. Devuelve cuántos cortó.
func (s *Service) CutFromOrg(ctx context.Context, c accounts.Caller, org store.Organization, only uuid.UUID) (int, error) {
	ctx = seeing(ctx, []uuid.UUID{org.ID})
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	q := store.New(tx)
	// El mismo cerrojo que emitir y rotar: una rotación a medias acaba antes y su token nuevo entra en el corte.
	if err := accounts.LockAccess(ctx, q, []uuid.UUID{org.ID}, nil, c.Actor.ID); err != nil {
		return 0, err
	}
	if err := mayCut(ctx, authz.New(q), c.Actor, org.ID); err != nil {
		return 0, err
	}
	all, err := orgAgentTokens(ctx, q, org.ID)
	if err != nil {
		return 0, err
	}
	var cut []OrgAgentToken
	var ids []uuid.UUID
	for _, t := range all {
		if only == uuid.Nil || t.ID == only {
			cut, ids = append(cut, t), append(ids, t.ID)
		}
	}
	if len(cut) == 0 {
		if only != uuid.Nil {
			return 0, &accounts.Error{Kind: accounts.KindNotFound, Msg: "Ese token ya no está en la lista: venció, se revocó o ya no tiene acceso."}
		}
		return 0, nil
	}
	if err := q.MarkTokenOrgCuts(ctx, store.MarkTokenOrgCutsParams{OrgID: org.ID, CutBy: c.Actor.ID, Ids: ids}); err != nil {
		return 0, err
	}
	if err := q.MarkPolicyOrgCuts(ctx, store.MarkPolicyOrgCutsParams{OrgID: org.ID, CutBy: c.Actor.ID, Ids: ids}); err != nil {
		return 0, err
	}
	if err := q.MarkGrantOrgCuts(ctx, store.MarkGrantOrgCutsParams{OrgID: org.ID, CutBy: c.Actor.ID, Ids: ids}); err != nil {
		return 0, err
	}
	if err := q.MailTokenOrgCuts(ctx, store.MailTokenOrgCutsParams{OrgID: org.ID, CutBy: c.Actor.ID, Ids: ids}); err != nil {
		return 0, err
	}
	if err := q.TrimTokensOutOfOrg(ctx, store.TrimTokensOutOfOrgParams{OrgID: org.ID, Revoker: c.Actor.ID}); err != nil {
		return 0, err
	}
	for _, t := range cut {
		detail := map[string]any{"titular": t.Agent}
		if t.Own {
			detail["nombre"] = t.Name
		}
		if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TokenOrgCut, ResourceKind: "token", ResourceID: t.ID.String(), IP: c.IP,
			Detail: detail}.By(c.Actor)); err != nil {
			return 0, err
		}
	}
	return len(cut), tx.Commit(ctx)
}
