// Package copiarorg compara la configuración de dos organizaciones de la misma persona dueña y copia la de una en la otra
// (internal/web/ayuda/copiar-organizacion.md).
//
// Qué entra: privilegios de los miembros, lo que se exige en seguridad, roles propios y equipos vacíos. No entran personas,
// accesos, secretos, SSO, dominios, tokens ni webhooks.
//
// La copia nunca da más a nadie: solo endurece ajustes, crea roles y equipos que no tiene nadie y no suma permisos a un
// rol que ya está puesto. Lo que aflojaría se enseña y se cambia a mano. Cada cambio se hace con la misma función que el
// formulario de ese ajuste, con sus comprobaciones.
package copiarorg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
)

// Service junta lo que hace falta. Tokens solo se usa al copiar.
type Service struct {
	Q        store.Querier
	Authz    *authz.Authorizer
	Accounts *accounts.Service
	Tokens   *tokens.Service
	// Lang es el idioma de lo que se enseña; vacío, español (la API).
	Lang idioma.Lengua
}

// words es el contexto con el que se escribe lo que se enseña.
func (s *Service) words() context.Context {
	l := s.Lang
	if l == "" {
		l = idioma.ES
	}
	return idioma.Con(context.Background(), string(l))
}

// dicho es un texto que todavía no tiene idioma.
type dicho = func(context.Context) string

// Las secciones de un cambio.
const (
	SectionPrivileges = "privileges"
	SectionSecurity   = "security"
	SectionRole       = "role"
	SectionTeam       = "team"
)

// Sections son las secciones en el orden en que se enseñan.
var Sections = []string{SectionPrivileges, SectionSecurity, SectionRole, SectionTeam}

// SectionName es el título de una sección.
func SectionName(ctx context.Context, s string) string {
	switch s {
	case SectionPrivileges:
		return textos.OrgBSecPrivilegios.T(ctx)
	case SectionSecurity:
		return textos.OrgBSecSeguridad.T(ctx)
	case SectionRole:
		return textos.OrgBSecRoles.T(ctx)
	case SectionTeam:
		return textos.OrgBSecEquipos.T(ctx)
	}
	return s
}

// Change es una diferencia: cómo está en el origen (From) y cómo está en el destino (To).
type Change struct {
	// ID identifica la diferencia tal como se vio: si el origen o el destino cambian, cambia.
	ID      string `json:"id"`
	Section string `json:"section"`
	Setting string `json:"setting"`
	Label   string `json:"label"`
	From    string `json:"from"`
	To      string `json:"to"`
	// Why dice por qué no se copia; vacío, se puede copiar.
	Why  string `json:"not_copied_because,omitempty"`
	Note string `json:"note,omitempty"`
}

// Copyable dice si la copia puede hacer este cambio.
func (c Change) Copyable() bool { return c.Why == "" }

// Report es la comparación.
type Report struct {
	From    string   `json:"from"`
	To      string   `json:"to"`
	Changes []Change `json:"changes"`
	// OnlyInTarget son los roles y equipos que el destino tiene y el origen no. La copia no quita nada.
	OnlyInTarget []string `json:"only_in_target"`
	// ExistingTeams son los equipos que están en las dos: no se tocan.
	ExistingTeams []string `json:"teams_in_both"`
}

// CopyableCount es cuántos cambios puede hacer la copia.
func (r Report) CopyableCount() int {
	n := 0
	for _, c := range r.Changes {
		if c.Copyable() {
			n++
		}
	}
	return n
}

// Of son los cambios de una sección.
func (r Report) Of(section string) []Change {
	var out []Change
	for _, c := range r.Changes {
		if c.Section == section {
			out = append(out, c)
		}
	}
	return out
}

// Result es lo que pasó al copiar.
type Result struct {
	Done   []string
	Failed []string
	// Stale son los marcados que ya no eran como en la vista previa y no se aplicaron.
	Stale int
}

func forbidden(msg string) error {
	return &accounts.Error{Kind: accounts.KindForbidden, Msg: msg}
}

// mine dice si quien pide es dueña de la organización (o responde por el agente quien lo es) y puede leer su seguridad. Un
// token recortado a unos proyectos no lee lo de la organización.
func (s *Service) mine(ctx context.Context, c accounts.Caller, org uuid.UUID) (bool, error) {
	ctx = rls.WithOrg(ctx, org)
	if c.Actor.Token.ProjectBounded(org) || !s.Authz.Can(ctx, c.Actor, authz.OrgSecurityRead, authz.OrgRes(org)) {
		return false, nil
	}
	return s.Authz.OwnerSide(ctx, c.Actor, org)
}

// open comprueba que las dos son suyas y devuelve el origen y un contexto que ve las dos. El destino se mira primero: a
// quien no es su dueña no se le dice nada del origen.
func (s *Service) open(ctx context.Context, c accounts.Caller, fromSlug string, to store.Organization) (context.Context, store.Organization, error) {
	var from store.Organization
	ok, err := s.mine(ctx, c, to.ID)
	if err != nil {
		return ctx, from, err
	}
	if !ok {
		return ctx, from, forbidden(textos.OrgBSoloDuenaDos.T(s.words()))
	}
	fromSlug = strings.ToLower(strings.TrimSpace(fromSlug))
	if fromSlug == strings.ToLower(to.Slug) {
		return ctx, from, &accounts.Error{Msg: textos.OrgBDosDistintas.T(s.words()), Kind: accounts.KindConflict}
	}
	gone := &accounts.Error{Kind: accounts.KindNotFound, Msg: textos.OrgBNoEsTuOrg.T(s.words())}
	from, err = s.Q.GetOrgBySlug(ctx, fromSlug)
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, from, gone
	}
	if err != nil {
		return ctx, from, err
	}
	if ok, err = s.mine(ctx, c, from.ID); err != nil {
		return ctx, from, err
	}
	if !ok {
		return ctx, store.Organization{}, gone
	}
	return rls.WithOrgs(ctx, to.ID, from.ID), from, nil
}

// Compare enseña en qué se diferencia `to` de la organización `fromSlug`. No cambia nada.
func (s *Service) Compare(ctx context.Context, c accounts.Caller, fromSlug string, to store.Organization) (Report, error) {
	ctx, from, err := s.open(ctx, c, fromSlug, to)
	if err != nil {
		return Report{}, err
	}
	p, err := s.plan(ctx, c, from, to)
	if err != nil {
		return Report{}, err
	}
	return p.report, nil
}

// Apply hace los cambios marcados (por su ID). Solo una persona, con su sesión, dueña de las dos.
func (s *Service) Apply(ctx context.Context, c accounts.Caller, fromSlug string, to store.Organization, ids []string) (Result, error) {
	var res Result
	if !c.Actor.IsHuman() || c.Actor.Token != nil {
		return res, forbidden(textos.OrgBCopiaEnWeb.T(s.words()))
	}
	ctx, from, err := s.open(ctx, c, fromSlug, to)
	if err != nil {
		return res, err
	}
	p, err := s.plan(ctx, c, from, to)
	if err != nil {
		return res, err
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var chosen []item
	for _, it := range p.items {
		if want[it.ID] && it.Copyable() {
			chosen = append(chosen, it)
			delete(want, it.ID)
		}
	}
	res.Stale = len(want)

	ctx = rls.WithOrg(ctx, to.ID)
	var done []string
	ok := func(it item) {
		res.Done = append(res.Done, it.Label)
		done = append(done, it.Setting)
	}
	fail := func(it item, err error) {
		res.Failed = append(res.Failed, it.Label+": "+s.reason(ctx, err))
	}

	// Equipos (los padres van antes en el plan) y roles.
	created := map[string]uuid.UUID{}
	for _, it := range chosen {
		if it.team == nil {
			continue
		}
		if err := s.createTeam(ctx, c, to, *it.team, created); err != nil {
			fail(it, err)
			continue
		}
		ok(it)
	}
	for _, it := range chosen {
		if it.role == nil {
			continue
		}
		if err := it.role(ctx); err != nil {
			fail(it, err)
			continue
		}
		ok(it)
	}

	// Los privilegios se guardan juntos: lo que hay en el destino con lo marcado encima.
	in := p.privileges
	var privs []item
	for _, it := range chosen {
		if it.privilege != nil {
			it.privilege(&in)
			privs = append(privs, it)
		}
	}
	if len(privs) > 0 {
		err := s.Accounts.SetMemberPrivileges(ctx, c, to, in)
		for _, it := range privs {
			if err != nil {
				fail(it, err)
			} else {
				ok(it)
			}
		}
	}

	// Seguridad, en el orden del plan: exigir dos pasos queda lo último.
	for _, it := range chosen {
		if it.security == nil {
			continue
		}
		if err := it.security(ctx); err != nil {
			fail(it, err)
			continue
		}
		ok(it)
	}

	if len(done) > 0 {
		if err := audit.Write(ctx, s.Q, audit.Event{OrgID: &to.ID, Action: audit.OrgConfigCopied, ResourceKind: "org", ResourceID: to.Slug, IP: c.IP,
			Detail: map[string]any{"desde": from.Slug, "cambios": done, "sin_salir": len(res.Failed)}}.By(c.Actor)); err != nil {
			return res, err
		}
	}
	return res, nil
}

// reason es lo que se enseña de un cambio que no salió.
func (s *Service) reason(ctx context.Context, err error) string {
	var ae *accounts.Error
	if errors.As(err, &ae) {
		return idioma.Mensaje(s.words(), err)
	}
	slog.ErrorContext(ctx, "no salió un cambio al copiar la configuración de una organización", "error", err)
	return textos.OrgBFalloNuestro.T(s.words())
}

type team struct {
	slug, name, desc, parent string
	rule                     store.TeamReviewRule
}

// createTeam crea un equipo sin nadie. Solo cuelga de otro creado en la misma copia: uno que ya existía puede tener accesos.
func (s *Service) createTeam(ctx context.Context, c accounts.Caller, to store.Organization, t team, created map[string]uuid.UUID) error {
	made, err := s.Accounts.CreateTeam(ctx, c, to, t.slug, t.name, t.desc)
	if err != nil {
		return err
	}
	created[t.slug] = made.ID
	if t.rule.On() {
		if err := s.Accounts.SetTeamReviewRule(ctx, c, to, made.ID, t.rule.Method, t.rule.Count); err != nil {
			return &accounts.Error{Kind: accounts.KindConflict, Msg: textos.OrgBEquipoSinReparto.T(s.words(), s.reason(ctx, err))}
		}
	}
	if parent, ok := created[t.parent]; ok {
		if err := s.Accounts.SetTeamParent(ctx, c, to, made.ID, &parent); err != nil {
			return &accounts.Error{Kind: accounts.KindConflict, Msg: textos.OrgBEquipoSinPadre.T(s.words(), t.parent, s.reason(ctx, err))}
		}
	}
	return nil
}

// item es un cambio con la forma de hacerlo. De privilege, security, role y team va como mucho uno.
type item struct {
	Change
	privilege func(*accounts.MemberPrivilegesInput)
	security  func(context.Context) error
	role      func(context.Context) error
	team      *team
}

type plan struct {
	report     Report
	items      []item
	privileges accounts.MemberPrivilegesInput // lo que hay hoy en el destino
	words      context.Context                // en qué idioma se escribe
}

// add apunta un cambio. seen es lo que distingue esta diferencia además de lo que se enseña.
func (p *plan) add(it item, from, to dicho, seen string) {
	// El ID sale del texto en español: no cambia con el idioma de quien mira.
	es := idioma.Con(context.Background(), string(idioma.ES))
	sum := sha256.Sum256([]byte(it.Setting + "\x00" + from(es) + "\x00" + to(es) + "\x00" + seen))
	it.From, it.To = from(p.words), to(p.words)
	it.ID = it.Setting + "@" + hex.EncodeToString(sum[:8])
	p.items = append(p.items, it)
	p.report.Changes = append(p.report.Changes, it.Change)
}

// settings es la configuración de una organización que se compara.
type settings struct {
	privileges                         accounts.MemberPrivilegesInput
	strongAuth, memberDomain, mailOnly bool
	approval                           bool
	sessionHours                       int
	ceiling                            authz.Role
	roles                              []store.ListCustomRolesRow
	teams                              []team
}

func (s *Service) read(ctx context.Context, slug string) (settings, error) {
	var out settings
	org, err := s.Q.GetOrgBySlug(ctx, slug)
	if err != nil {
		return out, err
	}
	p, err := authz.PrivilegesOf(ctx, s.Q, org.ID)
	if err != nil {
		return out, err
	}
	out.privileges = accounts.MemberPrivilegesInput{OwnersCreateProjects: p.OwnersCreateProjects, OwnersCreateTeams: p.OwnersCreateTeams,
		MaxVisibility: p.MaxVisibility, BaseRole: p.BaseRole, OwnersInviteOutside: p.OwnersInviteOutside}
	out.strongAuth, out.mailOnly, out.sessionHours = org.RequireStrongAuth, org.MailVerifiedDomainsOnly, int(org.SessionMaxHours)
	if out.memberDomain, err = s.Q.GetOrgMemberDomainOnly(ctx, org.ID); err != nil {
		return out, err
	}
	switch _, err := s.Q.GetTokenApprovalSince(ctx, org.ID); {
	case err == nil:
		out.approval = true
	case !errors.Is(err, pgx.ErrNoRows):
		return out, err
	}
	if out.ceiling, err = s.Authz.AgentCeiling(ctx, org.ID); err != nil {
		return out, err
	}
	if out.roles, err = s.Q.ListCustomRoles(ctx, org.ID); err != nil {
		return out, err
	}
	teams, err := s.Q.ListTeams(ctx, org.ID)
	if err != nil {
		return out, err
	}
	slugs := map[uuid.UUID]string{}
	for _, t := range teams {
		slugs[t.ID] = t.Slug
	}
	for _, t := range teams {
		rule, err := s.Accounts.TeamReviewRule(ctx, t.ID)
		if err != nil {
			return out, err
		}
		x := team{slug: t.Slug, name: t.Name, desc: t.Description, rule: rule}
		if t.ParentTeamID != nil {
			x.parent = slugs[*t.ParentTeamID]
		}
		out.teams = append(out.teams, x)
	}
	return out, nil
}

func yesNo(b bool) dicho {
	if b {
		return textos.OrgBSi.T
	}
	return textos.OrgBNo.T
}

// Cuanto mayor, más abierto. El valor vacío es «sin tope».
func visibilityOpenness(v string) int {
	switch v {
	case authz.VisPrivate:
		return 1
	case authz.VisInternal:
		return 2
	}
	return 3
}

func visibilityName(v string) dicho {
	switch v {
	case authz.VisPrivate:
		return textos.OrgBVisPrivadoMin.T
	case authz.VisInternal:
		return textos.OrgBVisInternoMin.T
	}
	return textos.OrgBSinTope.T
}

func roleOpenness(r authz.Role) int {
	if r == authz.RoleNone {
		return 100
	}
	return r.Rank()
}

func roleName(r authz.Role, none idioma.Texto) dicho {
	if r == authz.RoleNone {
		return none.T
	}
	return r.LabelIn
}

func hoursName(h int) dicho {
	if h == 0 {
		return textos.OrgBSinLimite.T
	}
	return func(ctx context.Context) string { return textos.OrgBHoras.T(ctx, h) }
}

func permLabels(ctx context.Context, perms []string) string {
	out := make([]string, len(perms))
	for i, p := range perms {
		if authz.Action(p) == authz.ProjectWiki {
			out[i] = textos.OrgBEscribirWiki.T(ctx)
		} else {
			out[i] = authz.ActionLabelIn(ctx, authz.Action(p))
		}
	}
	return strings.Join(out, "; ")
}

func roleText(r store.ListCustomRolesRow) dicho {
	return func(ctx context.Context) string {
		return textos.OrgBRolYAdemas.T(ctx, authz.Role(r.BaseRole).LabelIn(ctx), permLabels(ctx, r.Permissions))
	}
}

func (s *Service) plan(ctx context.Context, c accounts.Caller, from, to store.Organization) (plan, error) {
	p := plan{words: s.words(), report: Report{From: from.Slug, To: to.Slug, Changes: []Change{}, OnlyInTarget: []string{}, ExistingTeams: []string{}}}
	src, err := s.read(ctx, from.Slug)
	if err != nil {
		return p, err
	}
	dst, err := s.read(ctx, to.Slug)
	if err != nil {
		return p, err
	}
	p.privileges = dst.privileges
	p.privilegeChanges(src.privileges, dst.privileges)
	if err := s.securityChanges(ctx, &p, c, to, src, dst); err != nil {
		return p, err
	}
	s.roleChanges(&p, c, to, src.roles, dst.roles)
	p.teamChanges(src.teams, dst.teams)
	return p, nil
}

func (p *plan) setting(section, key string, label idioma.Texto, from, to dicho, tighter bool, it item) {
	it.Section, it.Setting, it.Label = section, key, label.T(p.words)
	if !tighter && it.Why == "" {
		it.Why = textos.OrgBAflojaria.T(p.words)
	}
	p.add(it, from, to, "")
}

func (p *plan) privilegeChanges(a, b accounts.MemberPrivilegesInput) {
	flag := func(key string, label idioma.Texto, from, to bool, set func(*accounts.MemberPrivilegesInput)) {
		if from != to {
			p.setting(SectionPrivileges, "privileges."+key, label, yesNo(from), yesNo(to), from, item{privilege: set})
		}
	}
	flag("owners_create_projects", textos.OrgBSoloDuenosProyectos, a.OwnersCreateProjects, b.OwnersCreateProjects,
		func(in *accounts.MemberPrivilegesInput) { in.OwnersCreateProjects = a.OwnersCreateProjects })
	flag("owners_create_teams", textos.OrgBSoloDuenosEquipos, a.OwnersCreateTeams, b.OwnersCreateTeams,
		func(in *accounts.MemberPrivilegesInput) { in.OwnersCreateTeams = a.OwnersCreateTeams })
	flag("owners_invite_outside", textos.OrgBSoloDuenosFuera, a.OwnersInviteOutside, b.OwnersInviteOutside,
		func(in *accounts.MemberPrivilegesInput) { in.OwnersInviteOutside = a.OwnersInviteOutside })
	if a.MaxVisibility != b.MaxVisibility {
		p.setting(SectionPrivileges, "privileges.max_visibility", textos.OrgBVisMaxima,
			visibilityName(a.MaxVisibility), visibilityName(b.MaxVisibility), visibilityOpenness(a.MaxVisibility) < visibilityOpenness(b.MaxVisibility),
			item{privilege: func(in *accounts.MemberPrivilegesInput) { in.MaxVisibility = a.MaxVisibility }})
	}
	if a.BaseRole != b.BaseRole {
		p.setting(SectionPrivileges, "privileges.base_role", textos.OrgBPermisoBase,
			roleName(authz.Role(a.BaseRole), textos.OrgBSinLimite), roleName(authz.Role(b.BaseRole), textos.OrgBSinLimite),
			roleOpenness(authz.Role(a.BaseRole)) < roleOpenness(authz.Role(b.BaseRole)),
			item{privilege: func(in *accounts.MemberPrivilegesInput) { in.BaseRole = a.BaseRole }})
	}
}

// securityChanges apunta las diferencias de seguridad en el orden en que se aplican.
func (s *Service) securityChanges(ctx context.Context, p *plan, c accounts.Caller, to store.Organization, a, b settings) error {
	verified, err := s.Q.ListVerifiedOrgDomains(ctx, to.ID)
	if err != nil {
		return err
	}
	needsDomain := func(on bool) string {
		if on && len(verified) == 0 {
			return textos.OrgBVerificaDominio.T(p.words)
		}
		return ""
	}
	if a.approval != b.approval {
		p.setting(SectionSecurity, "security.token_approval", textos.OrgBAccesosAprobacion, yesNo(a.approval), yesNo(b.approval), a.approval,
			item{security: func(ctx context.Context) error { return s.Tokens.SetApprovalRequired(ctx, c, to, a.approval) }})
	}
	if a.ceiling != b.ceiling {
		p.setting(SectionSecurity, "security.agent_ceiling", textos.OrgBTopeAgentes, roleName(a.ceiling, textos.OrgBSinTope), roleName(b.ceiling, textos.OrgBSinTope),
			roleOpenness(a.ceiling) < roleOpenness(b.ceiling),
			item{security: func(ctx context.Context) error { return s.Tokens.SetAgentCeiling(ctx, c, to, a.ceiling) }})
	}
	if a.memberDomain != b.memberDomain {
		p.setting(SectionSecurity, "security.member_domain_only", textos.OrgBSoloCorreoDominio, yesNo(a.memberDomain), yesNo(b.memberDomain), a.memberDomain,
			item{Change: Change{Why: needsDomain(a.memberDomain)},
				security: func(ctx context.Context) error { return s.Accounts.SetMemberDomain(ctx, c, to, a.memberDomain) }})
	}
	if a.mailOnly != b.mailOnly {
		p.setting(SectionSecurity, "security.mail_domain_only", textos.OrgBAvisosDominio, yesNo(a.mailOnly), yesNo(b.mailOnly), a.mailOnly,
			item{Change: Change{Why: needsDomain(a.mailOnly)},
				security: func(ctx context.Context) error { return s.Accounts.SetMailVerifiedDomainsOnly(ctx, c, to, a.mailOnly) }})
	}
	if a.sessionHours != b.sessionHours {
		tighter := a.sessionHours != 0 && (b.sessionHours == 0 || a.sessionHours < b.sessionHours)
		p.setting(SectionSecurity, "security.session_max_hours", textos.OrgBDuracionSesion, hoursName(a.sessionHours), hoursName(b.sessionHours), tighter,
			item{security: func(ctx context.Context) error { return s.Accounts.SetSessionMaxHours(ctx, c, to, a.sessionHours) }})
	}
	if a.strongAuth != b.strongAuth {
		it := item{security: func(ctx context.Context) error { return s.Accounts.SetStrongAuth(ctx, c, to, a.strongAuth) }}
		if a.strongAuth && c.Actor.IsHuman() && c.Actor.Token == nil {
			rep, err := s.Accounts.StrongAuthReport(rls.WithOrg(ctx, to.ID), c, to)
			if err != nil {
				return err
			}
			if !rep.CallerOK {
				it.Why = textos.OrgBCumplirlaTu.T(p.words)
			}
			if rep.Missing > 0 {
				it.Note = textos.OrgBSinDosPasos.T(p.words, to.Slug, rep.Missing)
			}
		}
		p.setting(SectionSecurity, "security.strong_auth", textos.OrgBExigirDosPasos, yesNo(a.strongAuth), yesNo(b.strongAuth), a.strongAuth, it)
	}
	return nil
}

func (s *Service) roleChanges(p *plan, c accounts.Caller, to store.Organization, src, dst []store.ListCustomRolesRow) {
	find := func(list []store.ListCustomRolesRow, name string) (store.ListCustomRolesRow, bool) {
		i := slices.IndexFunc(list, func(r store.ListCustomRolesRow) bool { return strings.EqualFold(r.Name, name) })
		if i < 0 {
			return store.ListCustomRolesRow{}, false
		}
		return list[i], true
	}
	for _, r := range src {
		in := accounts.CustomRoleInput{Name: r.Name, Base: authz.Role(r.BaseRole)}
		for _, x := range r.Permissions {
			in.Permissions = append(in.Permissions, authz.Action(x))
		}
		it := item{Change: Change{Section: SectionRole, Setting: "role:" + strings.ToLower(r.Name), Label: textos.OrgBRolNombre.T(p.words, r.Name)}}
		have, ok := find(dst, r.Name)
		if !ok {
			it.role = func(ctx context.Context) error {
				_, err := s.Accounts.CreateCustomRole(ctx, c, to, in)
				return err
			}
			p.add(it, roleText(r), textos.OrgBNoExiste.T, "")
			continue
		}
		adds := slices.ContainsFunc(r.Permissions, func(x string) bool { return !slices.Contains(have.Permissions, x) })
		removes := slices.ContainsFunc(have.Permissions, func(x string) bool { return !slices.Contains(r.Permissions, x) })
		if have.BaseRole == r.BaseRole && !adds && !removes {
			continue
		}
		switch {
		case have.BaseRole != r.BaseRole:
			it.Why = textos.OrgBOtraBase.T(p.words)
		case adds && have.Holders > 0:
			it.Why = textos.OrgBSumarDaMas.T(p.words, int(have.Holders))
		case removes && have.Holders > 0:
			it.Note = textos.OrgBPierdenQuitado.T(p.words, int(have.Holders))
		}
		it.role = func(ctx context.Context) error {
			// Lo que se comprobó arriba, otra vez: pudo asignarse entre la lectura y ahora.
			if adds {
				used, err := s.Q.ListCustomRoleProjects(ctx, store.ListCustomRoleProjectsParams{ID: have.ID, OrgID: to.ID})
				if err != nil {
					return err
				}
				if len(used) > 0 {
					return &accounts.Error{Kind: accounts.KindConflict, Msg: textos.OrgBRolPuesto.T(s.words())}
				}
			}
			_, err := s.Accounts.UpdateCustomRole(ctx, c, to, have.ID, in)
			return err
		}
		p.add(it, roleText(r), roleText(have), have.ID.String())
	}
	for _, r := range dst {
		if _, ok := find(src, r.Name); !ok {
			p.report.OnlyInTarget = append(p.report.OnlyInTarget, textos.OrgBRolNombre.T(p.words, r.Name))
		}
	}
}

func (p *plan) teamChanges(src, dst []team) {
	there := map[string]bool{}
	for _, t := range dst {
		there[t.slug] = true
	}
	here := map[string]team{}
	for _, t := range src {
		here[t.slug] = t
	}
	// Los padres antes que sus hijos.
	depth := func(t team) int {
		n := 0
		for t.parent != "" && n < len(src) {
			t, n = here[t.parent], n+1
		}
		return n
	}
	ordered := slices.Clone(src)
	slices.SortStableFunc(ordered, func(a, b team) int {
		if d := depth(a) - depth(b); d != 0 {
			return d
		}
		return strings.Compare(a.slug, b.slug)
	})
	for _, t := range ordered {
		if there[t.slug] {
			p.report.ExistingTeams = append(p.report.ExistingTeams, t.slug)
			continue
		}
		text := func(ctx context.Context) string {
			out := t.name
			if t.desc != "" {
				out += ": " + t.desc
			}
			if t.rule.On() {
				out += textos.OrgBReparte.T(ctx, t.rule.Method, t.rule.Count)
			}
			if t.parent != "" {
				out += textos.OrgBDentroDe.T(ctx, t.parent)
			}
			return out
		}
		it := item{team: &t, Change: Change{Section: SectionTeam, Setting: "team:" + t.slug, Label: textos.OrgBEquipoVacio.T(p.words, t.slug)}}
		switch {
		case t.parent != "" && there[t.parent]:
			it.Note = textos.OrgBPadreYaExiste.T(p.words, t.parent)
		case t.parent != "":
			it.Note = textos.OrgBQuedaraDentro.T(p.words, t.parent)
		}
		p.add(it, text, textos.OrgBNoExiste.T, "")
	}
	for _, t := range dst {
		if _, ok := here[t.slug]; !ok {
			p.report.OnlyInTarget = append(p.report.OnlyInTarget, textos.OrgBEquipoNombre.T(p.words, t.slug))
		}
	}
}
