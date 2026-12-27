package accounts

// El resumen de cumplimiento de una organización: quién no tiene dos pasos ni passkey, qué accesos llegan a ella escribiendo
// sin lista de proyectos y qué agentes no tienen un responsable activo. Solo lee.
//
// Los tokens y las aplicaciones de cada persona son suyos (como en «Quién puede qué»): de ellos sale cuántos son y qué
// permiten, nunca su nombre. Lo que la organización administra (tokens de sus agentes, aplicaciones instaladas) va con nombre.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Clases de ComplianceAccess.
const (
	ComplianceAccessPerson = "person"
	ComplianceAccessAgent  = "agent"
	ComplianceAccessApp    = "app"
)

// Por qué un agente sale en el resumen.
const (
	AgentNoResponsible       = "no_responsible"
	AgentResponsibleDisabled = "responsible_disabled"
	AgentResponsibleOutside  = "responsible_not_member"
)

// CompliancePerson es un miembro sin segundo paso.
type CompliancePerson struct {
	Account string `json:"account"`
	Role    string `json:"role"`
}

// ComplianceAgent es un agente sin responsable que responda hoy por él.
type ComplianceAgent struct {
	Account     string `json:"account"`
	Responsible string `json:"responsible,omitempty"`
	Reason      string `json:"reason"` // no_responsible | responsible_disabled | responsible_not_member
}

// ComplianceAccess es algo que llega a la organización escribiendo y sin lista de proyectos.
type ComplianceAccess struct {
	Kind string `json:"kind"` // person | agent | app
	// Account es el titular; vacío en una aplicación instalada.
	Account string `json:"account,omitempty"`
	// Name solo en lo que la organización administra: el token de un agente suyo o una aplicación instalada.
	Name string `json:"name,omitempty"`
	// Tokens y Apps cuentan tokens y aplicaciones autorizadas.
	Tokens int `json:"tokens"`
	Apps   int `json:"apps"`
	// Permissions son los de escritura que suman.
	Permissions []string `json:"permissions"`
}

// ComplianceSummary es el resumen.
type ComplianceSummary struct {
	Org                string             `json:"org"`
	RequiresStrongAuth bool               `json:"requires_strong_auth"`
	People             int                `json:"people"`
	WithoutStrongAuth  []CompliancePerson `json:"without_strong_auth"`
	// Unconfirmed son las personas sumadas sin que lo aceptaran: la organización no ve cómo protegen su cuenta.
	Unconfirmed []string           `json:"unconfirmed"`
	Agents      []ComplianceAgent  `json:"agents_without_responsible"`
	Broad       []ComplianceAccess `json:"broad_access"`
	// RequiresVerifiedDomain dice si solo entran como miembro cuentas con correo de un dominio verificado, y OutsideDomain
	// son los miembros que hoy no lo tienen (vacío sin dominios verificados).
	RequiresVerifiedDomain bool     `json:"requires_verified_domain"`
	OutsideDomain          []string `json:"members_outside_domain"`
}

// writePermissions son los permisos de esa lista con los que se cambia algo de una organización o de un proyecto.
func writePermissions(perms []string) []string {
	var out []string
	for _, p := range perms {
		if strings.HasSuffix(p, ".read") || strings.HasPrefix(p, "user.") || strings.HasPrefix(p, "account.") {
			continue
		}
		out = append(out, p)
	}
	return out
}

// broadWrites devuelve lo que una credencial puede cambiar en la organización sin lista de proyectos; nil si nada.
func broadWrites(org uuid.UUID, perms []string, projects, orgs []uuid.UUID) []string {
	if len(projects) > 0 || len(orgs) > 0 && !slices.Contains(orgs, org) {
		return nil
	}
	return writePermissions(perms)
}

func (a *ComplianceAccess) add(perms []string) {
	for _, p := range perms {
		if !slices.Contains(a.Permissions, p) {
			a.Permissions = append(a.Permissions, p)
		}
	}
	slices.Sort(a.Permissions)
}

// ComplianceOutside es el Role de un colaborador externo en WithoutStrongAuth.
const ComplianceOutside = "outside_collaborator"

// OrgCompliance arma el resumen. Es de dueños; en un token, authz.OrgSecurityRead marcado.
func (s *Service) OrgCompliance(ctx context.Context, c Caller, org store.Organization) (ComplianceSummary, error) {
	out := ComplianceSummary{Org: org.Slug, WithoutStrongAuth: []CompliancePerson{}, Unconfirmed: []string{}, OutsideDomain: []string{}, Agents: []ComplianceAgent{}, Broad: []ComplianceAccess{}}
	if c.Actor.Token.ProjectBounded(org.ID) {
		return out, s.denied(ctx, c, &org.ID, authz.OrgSecurityRead, "org", org.Slug)
	}
	if err := s.must(ctx, c, authz.OrgSecurityRead, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return out, err
	}
	err := s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
		cur, err := q.GetOrgBySlug(ctx, org.Slug)
		if err != nil {
			return errFijo(KindNotFound, textos.OrgCOrgNoExiste)
		}
		out.RequiresStrongAuth = cur.RequireStrongAuth
		domain, err := MemberDomainOf(ctx, q, org)
		if err != nil {
			return err
		}
		out.RequiresVerifiedDomain = domain.Required
		out.OutsideDomain = append(out.OutsideDomain, domain.Outsiders...)
		members, err := q.ListOrgMembersFactors(ctx, org.ID)
		if err != nil {
			return err
		}
		unconfirmed := map[uuid.UUID]bool{}
		for _, m := range members {
			out.People++
			switch {
			case m.Unaccepted && m.ID != c.Actor.ID && !c.Actor.Admin:
				unconfirmed[m.ID] = true
				out.Unconfirmed = append(out.Unconfirmed, m.Handle)
			case !m.HasPasskey && !m.HasTotp:
				out.WithoutStrongAuth = append(out.WithoutStrongAuth, CompliancePerson{Account: m.Handle, Role: m.Role})
			}
		}
		outside, err := q.ListOrgOutsideFactors(ctx, org.ID)
		if err != nil {
			return err
		}
		for _, m := range outside {
			out.People++
			if !m.HasPasskey && !m.HasTotp {
				out.WithoutStrongAuth = append(out.WithoutStrongAuth, CompliancePerson{Account: m.Handle, Role: ComplianceOutside})
			}
		}
		d, err := loadAccess(ctx, q, org, nil)
		if err != nil {
			return err
		}
		for _, u := range d.accounts {
			if u.DisabledAt.Valid || u.DeletedAt.Valid {
				continue
			}
			_, member := d.members[u.ID]
			switch {
			case u.Kind == "agent":
				if err := d.complianceAgent(ctx, u, member, &out); err != nil {
					return err
				}
			case member && !unconfirmed[u.ID]:
				if err := s.complianceCredentials(ctx, q, org.ID, u, ComplianceAccessPerson, &out); err != nil {
					return err
				}
				continue
			default:
				continue
			}
			// Los agentes de la organización van credencial a credencial; los de una persona, como los de ella.
			if u.ResponsibleOrgID != nil && *u.ResponsibleOrgID == org.ID {
				if err := s.complianceNamed(ctx, q, org.ID, u, &out); err != nil {
					return err
				}
			} else if u.ResponsibleUserID == nil || !unconfirmed[*u.ResponsibleUserID] {
				if err := s.complianceCredentials(ctx, q, org.ID, u, ComplianceAccessAgent, &out); err != nil {
					return err
				}
			}
		}
		apps, err := q.ListComplianceApps(ctx, org.ID)
		if err != nil {
			return err
		}
		for _, a := range apps {
			if perms := broadWrites(org.ID, a.Scopes, a.ProjectIds, nil); len(perms) > 0 {
				x := ComplianceAccess{Kind: ComplianceAccessApp, Name: a.Name, Apps: 1}
				x.add(perms)
				out.Broad = append(out.Broad, x)
			}
		}
		return nil
	})
	return out, err
}

// complianceAgent anota el agente si hoy nadie activo responde por él.
func (d *accessData) complianceAgent(ctx context.Context, u store.User, member bool, out *ComplianceSummary) error {
	switch {
	case u.ResponsibleOrgID != nil:
		return nil
	case u.ResponsibleUserID == nil:
		out.Agents = append(out.Agents, ComplianceAgent{Account: u.Handle, Reason: AgentNoResponsible})
		return nil
	}
	p, err := d.q.GetUser(ctx, *u.ResponsibleUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		out.Agents = append(out.Agents, ComplianceAgent{Account: u.Handle, Reason: AgentNoResponsible})
		return nil
	}
	if err != nil {
		return err
	}
	_, inside := d.members[p.ID]
	switch {
	case p.DisabledAt.Valid || p.DeletedAt.Valid:
		out.Agents = append(out.Agents, ComplianceAgent{Account: u.Handle, Responsible: p.Handle, Reason: AgentResponsibleDisabled})
	case member && !inside:
		out.Agents = append(out.Agents, ComplianceAgent{Account: u.Handle, Responsible: p.Handle, Reason: AgentResponsibleOutside})
	}
	return nil
}

// complianceCredentials suma en una fila los tokens y aplicaciones amplios de la cuenta, sin nombres.
func (s *Service) complianceCredentials(ctx context.Context, q *store.Queries, org uuid.UUID, u store.User, kind string, out *ComplianceSummary) error {
	x := ComplianceAccess{Kind: kind, Account: u.Handle}
	tokens, err := q.ListTokensOfUser(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, t := range tokens {
		if !t.ExpiresAt.Time.After(s.now()) {
			continue
		}
		if perms := broadWrites(org, t.Permissions, t.ProjectIds, nil); len(perms) > 0 {
			x.Tokens++
			x.add(perms)
		}
	}
	grants, err := q.ListOAuthGrantsOfUser(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, g := range grants {
		if perms := broadWrites(org, g.Scopes, g.ProjectIds, g.OrgIds); len(perms) > 0 {
			x.Apps++
			x.add(perms)
		}
	}
	if x.Tokens+x.Apps > 0 {
		out.Broad = append(out.Broad, x)
	}
	return nil
}

// complianceNamed lista, uno a uno, los tokens amplios de un agente de la organización.
func (s *Service) complianceNamed(ctx context.Context, q *store.Queries, org uuid.UUID, u store.User, out *ComplianceSummary) error {
	tokens, err := q.ListTokensOfUser(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, t := range tokens {
		if !t.ExpiresAt.Time.After(s.now()) {
			continue
		}
		if perms := broadWrites(org, t.Permissions, t.ProjectIds, nil); len(perms) > 0 {
			x := ComplianceAccess{Kind: ComplianceAccessAgent, Account: u.Handle, Name: t.Name, Tokens: 1}
			x.add(perms)
			out.Broad = append(out.Broad, x)
		}
	}
	return nil
}
