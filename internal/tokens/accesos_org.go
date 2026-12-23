package tokens

// Los accesos que alcanzan una organización y quitarle a uno el acceso solo a ella (docs/diseno/tokens-con-sso.md, «Todo lo
// que alcanza»). El corte es el mismo que el de los accesos de agente que no cumplen: definitivo para ese acceso, y en las
// demás organizaciones sigue igual. Ver y quitar es de dueños; quitar, además, de una persona.

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// MaxOrgAccess es cuántos accesos salen de una vez; con más, se filtra por cuenta.
const MaxOrgAccess = 500

// OrgAccess es un acceso vivo que alcanza la organización. No lleva nada de otras ni del valor del token.
type OrgAccess struct {
	ID uuid.UUID `json:"id"`
	// Kind es token, sesion (aplicación o sesión de jig y jh) o ci (política de identidad de CI).
	Kind        string `json:"kind"`
	Account     string `json:"account"`
	AccountName string `json:"account_name"`
	Agent       bool   `json:"agent"`
	// Own: es un agente de esta organización. Solo de esos, y de los propios, se ve el nombre del acceso.
	Own         bool       `json:"own_agent"`
	Name        string     `json:"name,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	Permissions []string   `json:"permissions,omitempty"`
	// AllProjects: sin lista, llega a todo lo que su cuenta alcance aquí. Projects son los de esta organización en su lista.
	AllProjects bool     `json:"all_projects"`
	Projects    []string `json:"projects,omitempty"`
	// Pending: espera que quien es dueño lo apruebe; mientras, no entra.
	Pending bool `json:"pending_approval"`
}

// OrgAccessFilter acota la lista. Cero: todo.
type OrgAccessFilter struct {
	Account string
	// Pending: solo los que esperan aprobación.
	Pending bool
	// Agents: nil, personas y agentes.
	Agents *bool
}

func mayReviewAccess(ctx context.Context, az *authz.Authorizer, actor authz.Actor, org uuid.UUID) error {
	if az.Can(ctx, actor, authz.OrgAccessReview, authz.OrgRes(org)) {
		return nil
	}
	return &accounts.Error{Kind: accounts.KindForbidden, Msg: "Solo quien es dueño de la organización ve y retira los accesos que la alcanzan (con un token, con org.access.review marcado)."}
}

func orgAccess(actor uuid.UUID, r store.ListOrgReachingAccessRow) OrgAccess {
	a := OrgAccess{ID: r.ID, Kind: r.Kind, Account: r.Handle, AccountName: r.DisplayName, Agent: r.Agente, Own: r.Propio,
		CreatedAt: r.CreatedAt.Time, Permissions: r.Permisos, AllProjects: r.SinLista, Projects: r.Proyectos, Pending: r.Pendiente}
	if r.Propio || r.UserID == actor {
		a.Name = r.Name
	}
	if r.LastUsedAt.Valid {
		a.LastUsedAt = &r.LastUsedAt.Time
	}
	if r.ExpiresAt.Valid {
		a.ExpiresAt = &r.ExpiresAt.Time
	}
	return a
}

// OrgReaching lista los accesos vivos que alcanzan la organización. truncated: había más de MaxOrgAccess.
func (s *Service) OrgReaching(ctx context.Context, c accounts.Caller, org store.Organization, f OrgAccessFilter) (out []OrgAccess, truncated bool, err error) {
	if err := mayReviewAccess(ctx, s.az, c.Actor, org.ID); err != nil {
		return nil, false, err
	}
	p := store.ListOrgReachingAccessParams{OrgID: org.ID, Agents: f.Agents, OnlyPending: f.Pending, Tope: MaxOrgAccess + 1}
	if f.Account != "" {
		p.Handle = &f.Account
	}
	rows, err := s.q.ListOrgReachingAccess(seeing(ctx, []uuid.UUID{org.ID}), p)
	if err != nil {
		return nil, false, err
	}
	if len(rows) > MaxOrgAccess {
		rows, truncated = rows[:MaxOrgAccess], true
	}
	for _, r := range rows {
		out = append(out, orgAccess(c.Actor.ID, r))
	}
	return out, truncated, nil
}

// CutOrgAccess quita a un acceso de la lista de OrgReaching el acceso a la organización. Lo que no alcanza esta organización
// contesta igual que lo que no existe.
func (s *Service) CutOrgAccess(ctx context.Context, c accounts.Caller, org store.Organization, id uuid.UUID) error {
	if !c.Actor.IsHuman() {
		return &accounts.Error{Kind: accounts.KindForbidden, Msg: "Quitar un acceso lo hace una persona."}
	}
	gone := &accounts.Error{Kind: accounts.KindNotFound, Msg: "Ese acceso no está en la lista: venció, se revocó o no llega a esta organización."}
	if id == uuid.Nil {
		return gone
	}
	ctx = seeing(ctx, []uuid.UUID{org.ID})
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := store.New(tx)
	// El mismo cerrojo que emitir y rotar: una rotación a medias acaba antes y su token nuevo entra en el corte.
	if err := accounts.LockAccess(ctx, q, []uuid.UUID{org.ID}, nil, c.Actor.ID); err != nil {
		return err
	}
	if err := mayReviewAccess(ctx, authz.New(q), c.Actor, org.ID); err != nil {
		return err
	}
	rows, err := q.ListOrgReachingAccess(ctx, store.ListOrgReachingAccessParams{OrgID: org.ID, Only: &id, Tope: 1})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return gone
	}
	t := orgAccess(c.Actor.ID, rows[0])
	ids := []uuid.UUID{id}
	if err := q.MarkTokenOrgCuts(ctx, store.MarkTokenOrgCutsParams{OrgID: org.ID, CutBy: c.Actor.ID, Ids: ids}); err != nil {
		return err
	}
	if err := q.MarkPolicyOrgCuts(ctx, store.MarkPolicyOrgCutsParams{OrgID: org.ID, CutBy: c.Actor.ID, Ids: ids}); err != nil {
		return err
	}
	if err := q.MarkGrantOrgCuts(ctx, store.MarkGrantOrgCutsParams{OrgID: org.ID, CutBy: c.Actor.ID, Ids: ids}); err != nil {
		return err
	}
	if err := q.MailOrgAccessRemoved(ctx, store.MailOrgAccessRemovedParams{OrgID: org.ID, CutBy: c.Actor.ID, ID: id}); err != nil {
		return err
	}
	if err := q.TrimTokensOutOfOrg(ctx, store.TrimTokensOutOfOrgParams{OrgID: org.ID, Revoker: c.Actor.ID}); err != nil {
		return err
	}
	detail := map[string]any{"titular": t.Account}
	if t.Name != "" {
		detail["nombre"] = t.Name
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TokenOrgCut, ResourceKind: "token", ResourceID: id.String(), IP: c.IP,
		Detail: detail}.By(c.Actor)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
