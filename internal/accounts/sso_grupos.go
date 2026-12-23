package accounts

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Reglas de grupos del SSO: qué rol y qué equipos recibe quien se suma según los grupos que manda el proveedor. Solo
// dueñas. Nunca hacen dueña a nadie, no salen de la organización de la conexión y no tocan el segundo paso de la persona.

const ssoMaxGroupRules = 100

// SSOGroupRule es una regla para la pantalla y la API.
type SSOGroupRule struct {
	ID       uuid.UUID
	Group    string
	Role     authz.Role // vacío: la regla no dice rol
	Team     string     // slug; vacío: sin equipo
	TeamName string
}

// SSOGroupRuleInput es el formulario de una regla.
type SSOGroupRuleInput struct {
	Group string
	Role  authz.Role
	Team  uuid.UUID // Nil: sin equipo
}

// SSOTeam es un equipo que da una regla.
type SSOTeam struct {
	ID   uuid.UUID
	Slug string
}

func ssoRoleRank(r string) int {
	switch authz.Role(r) {
	case authz.RoleReader:
		return 1
	case authz.RoleContributor:
		return 2
	case authz.RoleMaintainer:
		return 3
	}
	return 0 // owner y lo desconocido no cuentan
}

// SSOGroupGrant resuelve las reglas que tocan a una persona: el rol más alto que den (si ninguna da, el de la conexión) y
// los equipos, sin repetir.
func SSOGroupGrant(def string, rules []store.MatchSSOGroupRulesRow) (role string, teams []SSOTeam) {
	role = def
	if ssoRoleRank(role) == 0 {
		role = string(authz.RoleReader)
	}
	best := 0
	seen := map[uuid.UUID]bool{}
	for _, r := range rules {
		if r.Role != nil && ssoRoleRank(*r.Role) > best {
			best, role = ssoRoleRank(*r.Role), *r.Role
		}
		if r.TeamID != nil && r.TeamSlug != nil && !seen[*r.TeamID] {
			seen[*r.TeamID] = true
			teams = append(teams, SSOTeam{ID: *r.TeamID, Slug: *r.TeamSlug})
		}
	}
	return role, teams
}

// SSOGrantFor lee las reglas de la conexión para esos grupos.
func SSOGrantFor(ctx context.Context, q *store.Queries, conn store.SsoConnection, groups []string) (role string, teams []SSOTeam, err error) {
	var rules []store.MatchSSOGroupRulesRow
	if len(groups) > 0 {
		if rules, err = q.MatchSSOGroupRules(ctx, store.MatchSSOGroupRulesParams{OrgID: conn.OrgID, ConnectionID: conn.ID, Groups: groups}); err != nil {
			return "", nil, err
		}
	}
	role, teams = SSOGroupGrant(conn.DefaultRole, rules)
	return role, teams, nil
}

// AddSSOTeams suma a quien acaba de entrar en la organización a los equipos de sus grupos.
func AddSSOTeams(ctx context.Context, q *store.Queries, org uuid.UUID, u store.User, teams []SSOTeam, ip string) error {
	if len(teams) == 0 {
		return nil
	}
	o, err := q.GetOrg(ctx, org)
	if err != nil {
		return err
	}
	for _, t := range teams {
		if err := q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: t.ID, OrgID: org, UserID: u.ID}); err != nil {
			return err
		}
		if err := audit.Write(ctx, q, audit.Event{OrgID: &org, ActorID: u.ID, ActorKind: u.Kind, Action: audit.TeamMemberAdded, ResourceKind: "team", ResourceID: t.Slug, IP: ip,
			Detail: map[string]any{"usuario": u.Handle, "por": "sso"}}); err != nil {
			return err
		}
		if err := audit.Write(ctx, q, audit.Event{ActorID: u.ID, ActorKind: u.Kind, Action: audit.TeamJoined, ResourceKind: "user", ResourceID: u.Handle, IP: ip,
			Detail: map[string]any{"organización": o.Slug, "equipo": t.Slug}}); err != nil {
			return err
		}
	}
	return nil
}

// ssoGroupsState lee las reglas de la organización.
func ssoGroupsState(ctx context.Context, q *store.Queries, org uuid.UUID) ([]SSOGroupRule, error) {
	rows, err := q.ListSSOGroupRules(ctx, org)
	if err != nil {
		return nil, err
	}
	out := make([]SSOGroupRule, 0, len(rows))
	for _, r := range rows {
		g := SSOGroupRule{ID: r.ID, Group: r.GroupValue}
		if r.Role != nil {
			g.Role = authz.Role(*r.Role)
		}
		if r.TeamSlug != nil {
			g.Team = *r.TeamSlug
		}
		if r.TeamName != nil {
			g.TeamName = *r.TeamName
		}
		out = append(out, g)
	}
	return out, nil
}

// ssoEditConnection abre la conexión de la organización para cambiar algo de ella.
func (s *Service) ssoEditConnection(ctx context.Context, c Caller, org store.Organization, fn func(q *store.Queries, conn store.SsoConnection) error) error {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if err := s.enterprise(c); err != nil {
		return err
	}
	return s.tx(ctx, &org.ID, func(q *store.Queries) error {
		conn, err := q.GetSSOConnectionOfOrg(ctx, org.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("Primero guarda la conexión de inicio de sesión único.")
		} else if err != nil {
			return err
		}
		if err := s.adminMade(ctx, q, conn.CreatedBy); err != nil {
			return err
		}
		return fn(q, conn)
	})
}

// ssoRuleAudit anota el cambio como cambio de la conexión, así que las demás dueñas se enteran.
func ssoRuleAudit(ctx context.Context, q *store.Queries, c Caller, conn store.SsoConnection, detail map[string]any) error {
	return audit.Write(ctx, q, audit.Event{OrgID: &conn.OrgID, Action: audit.SSOConnectionUpdated, ResourceKind: "sso_connection", ResourceID: conn.ID.String(), IP: c.IP,
		Detail: detail}.By(c.Actor))
}

// AddSSOGroupRule añade una regla a la conexión de la organización.
func (s *Service) AddSSOGroupRule(ctx context.Context, c Caller, org store.Organization, in SSOGroupRuleInput) error {
	in.Group = strings.TrimSpace(in.Group)
	if in.Group == "" || len(in.Group) > 256 {
		return invalid("Escribe el grupo tal como lo manda el proveedor (hasta 256 caracteres).")
	}
	if in.Role != "" && ssoRoleRank(string(in.Role)) == 0 {
		return invalid("Un grupo puede dar el rol de lector, contribuidor o mantenedor; un dueño lo nombra otro dueño.")
	}
	if in.Role == "" && in.Team == uuid.Nil {
		return invalid("Elige qué da el grupo: un rol, un equipo o las dos cosas.")
	}
	err := s.ssoEditConnection(ctx, c, org, func(q *store.Queries, conn store.SsoConnection) error {
		if n, err := q.CountSSOGroupRules(ctx, org.ID); err != nil {
			return err
		} else if n >= ssoMaxGroupRules {
			return conflict("La organización ya tiene %d reglas de grupos.", ssoMaxGroupRules)
		}
		p := store.CreateSSOGroupRuleParams{OrgID: org.ID, ConnectionID: conn.ID, GroupValue: in.Group, CreatedBy: &c.Actor.ID}
		detail := map[string]any{"regla_de_grupo": "añadida", "grupo": in.Group}
		if in.Role != "" {
			role := string(in.Role)
			p.Role, detail["rol"] = &role, role
		}
		if in.Team != uuid.Nil {
			t, err := teamOf(ctx, q, org.ID, in.Team)
			if err != nil {
				return err
			}
			if err := teamWithinReach(ctx, q, c.Actor, t.ID); err != nil {
				return err
			}
			p.TeamID, detail["equipo"] = &t.ID, t.Slug
		}
		if err := q.CreateSSOGroupRule(ctx, p); err != nil {
			return err
		}
		return ssoRuleAudit(ctx, q, c, conn, detail)
	})
	if isUnique(err) {
		return conflict("Ese grupo ya tiene una regla con ese equipo: quítala antes de cambiarla.")
	}
	return err
}

// RemoveSSOGroupRule quita una regla. No saca a nadie de donde ya esté.
func (s *Service) RemoveSSOGroupRule(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) error {
	return s.ssoEditConnection(ctx, c, org, func(q *store.Queries, conn store.SsoConnection) error {
		group, err := q.DeleteSSOGroupRule(ctx, store.DeleteSSOGroupRuleParams{ID: id, OrgID: org.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("Esa regla ya no existe.")
		} else if err != nil {
			return err
		}
		return ssoRuleAudit(ctx, q, c, conn, map[string]any{"regla_de_grupo": "quitada", "grupo": group})
	})
}

// SetSSOGroupsAttr dice de qué claim (OIDC) o atributo (SAML) salen los grupos; vacío, los nombres habituales.
func (s *Service) SetSSOGroupsAttr(ctx context.Context, c Caller, org store.Organization, name string) error {
	name = strings.TrimSpace(name)
	if len(name) > 256 {
		return invalid("El nombre del atributo de los grupos admite hasta 256 caracteres.")
	}
	return s.ssoEditConnection(ctx, c, org, func(q *store.Queries, conn store.SsoConnection) error {
		if err := q.SetSSOGroupsAttr(ctx, store.SetSSOGroupsAttrParams{ID: conn.ID, GroupsAttr: name}); err != nil {
			return err
		}
		return ssoRuleAudit(ctx, q, c, conn, map[string]any{"atributo_de_grupos": name})
	})
}

// SSOTestGrant dice, para la entrada de prueba, qué grupos llegaron y qué recibiría alguien nuevo con ellos.
func (s *Service) SSOTestGrant(ctx context.Context, conn store.SsoConnection, groups []string) (string, error) {
	if len(groups) == 0 {
		return "No llegó ningún grupo.", nil
	}
	var role string
	var teams []SSOTeam
	err := s.tx(ctx, &conn.OrgID, func(q *store.Queries) (err error) {
		role, teams, err = SSOGrantFor(ctx, q, conn, groups)
		return err
	})
	if err != nil {
		return "", err
	}
	shown := groups
	if len(shown) > 8 {
		shown = shown[:8]
	}
	msg := "Grupos recibidos: " + strings.Join(shown, ", ")
	if more := len(groups) - len(shown); more > 0 {
		msg += " y más"
	}
	msg += ". Alguien nuevo con ellos entraría como " + strings.ToLower(authz.Role(role).Label())
	if len(teams) > 0 {
		names := make([]string, len(teams))
		for i, t := range teams {
			names[i] = t.Slug
		}
		msg += ", en los equipos " + strings.Join(names, ", ")
	}
	return msg + ".", nil
}
