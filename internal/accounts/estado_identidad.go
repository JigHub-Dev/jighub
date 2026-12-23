package accounts

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Estado de la identidad de empresa de una organización: la conexión SSO y la sincronización SCIM. Solo lectura, para la API,
// jh, MCP y la pantalla de SCIM. No lleva secretos, direcciones IP ni datos de las personas.

// IdentityStatus es lo que se ve.
type IdentityStatus struct {
	Org  string       `json:"org"`
	SSO  *IdentitySSO `json:"sso"` // null: sin conexión
	SCIM IdentitySCIM `json:"scim"`
}

// IdentitySSO resume la conexión.
type IdentitySSO struct {
	Protocol    string            `json:"protocol"`
	State       string            `json:"state"` // draft | active
	Tested      bool              `json:"tested"`
	Required    bool              `json:"required"`
	JIT         bool              `json:"jit"`
	DefaultRole string            `json:"default_role"`
	Domains     []string          `json:"verified_domains"`
	GroupRules  int               `json:"group_rules"`
	Rules       []IdentityRule    `json:"rules"`
	Expiries    []IdentityExpiry  `json:"expiries"`
	Failures    []IdentityFailure `json:"rejected_logins"`
}

// IdentityRule es lo que da un grupo del proveedor a quien entra. Se cambian solo en la web.
type IdentityRule struct {
	Group string `json:"group"`
	Role  string `json:"role,omitempty"`
	Team  string `json:"team,omitempty"` // nombre corto
}

// IdentityExpiry es una fecha que rompe la entrada cuando llega.
type IdentityExpiry struct {
	What    string    `json:"what"`
	At      time.Time `json:"at"`
	Expired bool      `json:"expired"`
	Soon    bool      `json:"soon"`
}

// IdentityFailure es una entrada rechazada.
type IdentityFailure struct {
	At     time.Time `json:"at"`
	Where  string    `json:"where"`
	Reason string    `json:"reason"`
	Hint   string    `json:"hint,omitempty"`
}

// Estados de la sincronización SCIM.
const (
	ScimOff     = "off"      // ni tokens ni nada sincronizado
	ScimNoToken = "no_token" // hubo sincronización, pero ningún token vale ya
	ScimWaiting = "waiting"  // hay token y el proveedor todavía no llamó
	ScimInUse   = "in_use"
)

// IdentitySCIM resume la sincronización.
type IdentitySCIM struct {
	State       string          `json:"state"`
	LastSync    *time.Time      `json:"last_sync_at,omitempty"`
	ActiveUsers int             `json:"active_users"`
	Deactivated int             `json:"deactivated_users"`
	Groups      int             `json:"groups"`
	Rejected    int             `json:"rejected_30d"`
	Tokens      []IdentityToken `json:"tokens"`
}

// IdentityToken es un token SCIM sin revocar; nunca su valor.
type IdentityToken struct {
	Name     string     `json:"name"`
	Role     string     `json:"default_role"`
	Expires  time.Time  `json:"expires_at"`
	Expired  bool       `json:"expired"`
	LastUsed *time.Time `json:"last_used_at,omitempty"`
}

// ScimSyncOf resume la sincronización a partir de los tokens y de lo que hay enlazado.
func ScimSyncOf(tokens []store.ScimToken, count store.CountScimResourcesRow, rejected int, now time.Time) IdentitySCIM {
	out := IdentitySCIM{ActiveUsers: int(count.ActiveUsers), Deactivated: int(count.InactiveUsers), Groups: int(count.Groups), Rejected: rejected, Tokens: []IdentityToken{}}
	alive := false
	for _, t := range tokens {
		tok := IdentityToken{Name: t.Name, Role: t.DefaultRole, Expires: t.ExpiresAt.Time, Expired: !t.ExpiresAt.Time.After(now)}
		if t.LastUsedAt.Valid {
			at := t.LastUsedAt.Time
			tok.LastUsed = &at
			if out.LastSync == nil || at.After(*out.LastSync) {
				out.LastSync = &at
			}
		}
		alive = alive || !tok.Expired
		out.Tokens = append(out.Tokens, tok)
	}
	linked := out.ActiveUsers+out.Deactivated+out.Groups > 0
	switch {
	case alive && (out.LastSync != nil || linked):
		out.State = ScimInUse
	case alive:
		out.State = ScimWaiting
	case linked || len(tokens) > 0:
		out.State = ScimNoToken
	default:
		out.State = ScimOff
	}
	return out
}

func (s *Service) scimSync(ctx context.Context, q *store.Queries, org store.Organization) (IdentitySCIM, error) {
	tokens, err := q.ListScimTokens(ctx, org.ID)
	if err != nil {
		return IdentitySCIM{}, err
	}
	count, err := q.CountScimResources(ctx, org.ID)
	if err != nil {
		return IdentitySCIM{}, err
	}
	rejected, err := q.CountScimDenied(ctx, &org.ID)
	if err != nil {
		return IdentitySCIM{}, err
	}
	return ScimSyncOf(tokens, count, int(rejected), s.now()), nil
}

// OrgIdentity es el estado de SSO y SCIM de la organización. Es de dueños; en un token, authz.OrgSecurityRead marcado.
func (s *Service) OrgIdentity(ctx context.Context, c Caller, org store.Organization) (IdentityStatus, error) {
	out := IdentityStatus{Org: org.Slug}
	if c.Actor.Token.ProjectBounded(org.ID) {
		return out, s.denied(ctx, c, &org.ID, authz.OrgSecurityRead, "org", org.Slug)
	}
	if err := s.must(ctx, c, authz.OrgSecurityRead, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return out, err
	}
	var conn *store.SsoConnection
	err := s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		if out.SCIM, err = s.scimSync(ctx, q, org); err != nil {
			return err
		}
		cn, err := q.GetSSOConnectionOfOrg(ctx, org.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		conn = &cn
		cur, err := q.GetOrgBySlug(ctx, org.Slug)
		if err != nil {
			return err
		}
		sso := &IdentitySSO{Protocol: cn.Protocol, State: cn.State, Tested: cn.TestedAt.Valid, Required: cur.RequireSso, JIT: cn.JitEnabled, DefaultRole: cn.DefaultRole,
			Domains: []string{}, Expiries: []IdentityExpiry{}, Failures: []IdentityFailure{}}
		domains, err := q.ListVerifiedOrgDomains(ctx, org.ID)
		if err != nil {
			return err
		}
		sso.Domains = append(sso.Domains, domains...)
		rules, err := ssoGroupsState(ctx, q, org.ID)
		if err != nil {
			return err
		}
		sso.GroupRules, sso.Rules = len(rules), []IdentityRule{}
		for _, r := range rules {
			sso.Rules = append(sso.Rules, IdentityRule{Group: r.Group, Role: string(r.Role), Team: r.Team})
		}
		out.SSO = sso
		return nil
	})
	if err != nil || conn == nil {
		return out, err
	}
	for _, e := range SSOExpiries(*conn, s.now()) {
		out.SSO.Expiries = append(out.SSO.Expiries, IdentityExpiry{What: e.Kind, At: e.At, Expired: e.Expired, Soon: e.Soon})
	}
	failures, err := s.ssoFailures(ctx, org.ID)
	if err != nil {
		return out, err
	}
	for _, f := range failures {
		out.SSO.Failures = append(out.SSO.Failures, IdentityFailure{At: f.At, Where: f.Where(), Reason: f.Reason, Hint: f.Hint()})
	}
	return out, nil
}

// ScimStatus es el resumen de la sincronización para la pantalla de SCIM.
func (s *Service) ScimStatus(ctx context.Context, c Caller, org store.Organization) (IdentitySCIM, error) {
	var out IdentitySCIM
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return out, err
	}
	err := s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		out, err = s.scimSync(ctx, q, org)
		return err
	})
	return out, err
}
