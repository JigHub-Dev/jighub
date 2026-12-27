package accounts

// «Quién puede qué»: de dónde le viene a cada cuenta (persona o agente) lo que puede en una organización y en sus proyectos.
//
// El rol de cada fila lo dice internal/authz (OrgRole, ProjectRole y Decide), preguntando por esa cuenta sin la red ni la
// sesión de quien mira; las fuentes son las mismas filas que authz lee. Así el informe no puede decir una cosa y la puerta otra.
//
// Lo ve quien administra la organización o el proyecto (authz.OrgAccessReport, ProjectAccessReport). Lo propio, y lo de los
// agentes de los que se responde, lo ve cada quien: MyAccess, que además solo enseña lo que esta petición puede abrir.

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/hojacsv"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxAccessRows es cuántas filas lleva un informe como mucho: cada una se decide con authz.
const MaxAccessRows = 5000

// Clases de fuente de un permiso.
const (
	AccessFromOrg      = "organizacion"
	AccessFromProject  = "proyecto"
	AccessFromTeam     = "equipo"
	AccessFromInstance = "instalacion"
)

// AccessSource es una razón por la que una cuenta tiene un rol.
type AccessSource struct {
	Kind string `json:"kind"`
	Role string `json:"role"`
	// Team es el equipo que tiene el rol; ViaTeam, el subequipo donde está apuntada la cuenta si el rol se hereda del padre.
	Team    string `json:"team,omitempty"`
	ViaTeam string `json:"via_team,omitempty"`
	// CustomRole es el rol propio de la organización que acompaña a ese rol, con lo que suma.
	CustomRole string   `json:"custom_role,omitempty"`
	Adds       []string `json:"adds,omitempty"`
	// Directory: la pertenencia o el equipo los llena el proveedor de identidad (SCIM).
	Directory bool       `json:"directory,omitempty"`
	JoinedBy  *time.Time `json:"joined_by_link_at,omitempty"`
	GrantedBy string     `json:"granted_by,omitempty"`
	// ExpiresAt es cuándo deja de valer un acceso temporal y Then el rol al que vuelve (vacío: se queda sin él).
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Then      string     `json:"then,omitempty"`
}

// Text es la fuente en una frase, en español: es lo que va en la descarga.
func (s AccessSource) Text() string { return s.TextIn(enEspanol) }

// TextIn es la fuente en una frase, en el idioma de ctx.
func (s AccessSource) TextIn(ctx context.Context) string {
	var b strings.Builder
	switch s.Kind {
	case AccessFromInstance:
		b.WriteString(textos.OrgEAdministraInstalacion.T(ctx))
	case AccessFromOrg:
		if s.Role == string(authz.RoleOwner) {
			b.WriteString(textos.OrgEDuenaDeOrg.T(ctx))
		} else {
			b.WriteString(textos.OrgEMiembroDeOrg.T(ctx))
		}
		if s.Directory {
			b.WriteString(textos.OrgELoGestionaSCIM.T(ctx))
		}
	case AccessFromProject:
		b.WriteString(textos.OrgERolEnProyecto.T(ctx))
		if s.GrantedBy != "" {
			b.WriteString(textos.OrgEDadoPor.T(ctx, s.GrantedBy))
		}
	case AccessFromTeam:
		if s.ViaTeam != "" && s.ViaTeam != s.Team {
			b.WriteString(textos.OrgEEquipoHeredado.T(ctx, s.ViaTeam, s.Team))
		} else {
			b.WriteString(textos.OrgEEquipo.T(ctx, s.Team))
		}
		if s.Directory {
			b.WriteString(textos.OrgELoLlenaSCIM.T(ctx))
		}
	default:
		b.WriteString(s.Kind)
	}
	if s.CustomRole != "" {
		var adds []string
		for _, p := range s.Adds {
			adds = append(adds, strings.ToLower(authz.ActionLabelIn(ctx, authz.Action(p))))
		}
		b.WriteString(textos.OrgERolPropioSuma.T(ctx, s.CustomRole, strings.Join(adds, ", ")))
	}
	if s.JoinedBy != nil {
		b.WriteString(textos.OrgEEntroConEnlace.T(ctx, s.JoinedBy.UTC().Format(AccessDateLayout)))
	}
	if s.ExpiresAt != nil {
		// La fecha se guarda como el instante en que acaba el día.
		b.WriteString(textos.OrgETemporalHasta.T(ctx, s.ExpiresAt.UTC().Add(-time.Second).Format(AccessDateLayout)))
		if s.Then != "" {
			b.WriteString(textos.OrgEDespues.T(ctx, strings.ToLower(authz.Role(s.Then).LabelIn(ctx))))
		}
	}
	return b.String()
}

// AccessRow es lo que una cuenta puede hoy en una organización (Project vacío) o en un proyecto.
type AccessRow struct {
	Org         string `json:"org"`
	Project     string `json:"project,omitempty"`
	Account     string `json:"account"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Responsible string `json:"responsible,omitempty"`
	// Role es el rol que vale hoy según los permisos; vacío: hoy no puede, aunque tenga de dónde.
	Role    string         `json:"role"`
	Sources []AccessSource `json:"sources"`
	Notes   []string       `json:"notes,omitempty"`
	// notesIn son las mismas notas en el idioma de quien mira; Notes se queda en español para la API y la descarga.
	notesIn []func(context.Context) string
}

func (r *AccessRow) note(ver func(context.Context) string) {
	r.Notes = append(r.Notes, ver(enEspanol))
	r.notesIn = append(r.notesIn, ver)
}

// NotesIn son las notas en el idioma de ctx.
func (r AccessRow) NotesIn(ctx context.Context) []string {
	var out []string
	for _, ver := range r.notesIn {
		out = append(out, ver(ctx))
	}
	return out
}

// ResponsibleIn es Responsible en el idioma de ctx.
func (r AccessRow) ResponsibleIn(ctx context.Context) string {
	if r.Responsible == textos.OrgEOtraOrg.En(idioma.ES) {
		return textos.OrgEOtraOrg.T(ctx)
	}
	return r.Responsible
}

// AccessProjectIn es un nombre de AccessCredential.Projects en el idioma de ctx.
func AccessProjectIn(ctx context.Context, project string) string {
	if project == textos.OrgEOtraOrgEntre.En(idioma.ES) {
		return textos.OrgEOtraOrgEntre.T(ctx)
	}
	return project
}

// AccessPending es algo que todavía no da acceso a nadie: un enlace o una invitación sin contestar.
type AccessPending struct {
	Project string `json:"project,omitempty"`
	Role    string `json:"role"`
	// Account es a quién se invitó por su nombre; vacío en un enlace, que vale para quien lo tenga.
	Account   string     `json:"account,omitempty"`
	CreatedBy string     `json:"created_by,omitempty"`
	Note      string     `json:"note,omitempty"`
	UsesLeft  int        `json:"uses_left,omitempty"`
	ExpiresAt time.Time  `json:"expires_at"`
	Until     *time.Time `json:"access_until,omitempty"`
}

// Clases de credencial.
const (
	CredentialToken   = "token"
	CredentialSession = "sesion"
	CredentialCI      = "ci"
	CredentialApp     = "aplicacion"
	CredentialRunner  = "runner"
	CredentialSCIM    = "scim"
)

// AccessCredential es algo que actúa en la organización. No suma permisos: puede como mucho lo que su titular.
type AccessCredential struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Account es el titular; vacío en una aplicación instalada.
	Account string `json:"account,omitempty"`
	// Projects vacío: todo lo que alcance su titular (o, en una aplicación, toda la organización).
	Projects  []string   `json:"projects,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	LastUsed  *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// Pending: la organización exige aprobar los accesos y este espera a una dueña; mientras, no entra en ella.
	Pending bool `json:"pending_approval,omitempty"`
}

// AccessReport es el informe.
type AccessReport struct {
	Org     string `json:"org,omitempty"`
	Project string `json:"project,omitempty"`
	Account string `json:"account,omitempty"`
	// Public: el proyecto lo lee cualquiera, también sin cuenta. No se enumera a nadie por eso.
	Public      bool               `json:"public,omitempty"`
	Rows        []AccessRow        `json:"rows"`
	Pending     []AccessPending    `json:"pending"`
	Credentials []AccessCredential `json:"credentials"`
	Truncated   bool               `json:"truncated"`
	// Hidden cuenta, en el informe propio, las filas de sitios que desde aquí no se pueden abrir.
	Hidden int `json:"hidden,omitempty"`
}

func emptyReport() AccessReport {
	return AccessReport{Rows: []AccessRow{}, Pending: []AccessPending{}, Credentials: []AccessCredential{}}
}

func (r *AccessReport) add(row AccessRow) bool {
	if len(r.Rows) >= MaxAccessRows {
		r.Truncated = true
		return false
	}
	r.Rows = append(r.Rows, row)
	return true
}

// accessData es lo leído de una organización.
type accessData struct {
	q        *store.Queries
	az       *authz.Authorizer
	org      store.Organization
	projects []store.Project
	accounts []store.User
	members  map[uuid.UUID]store.ListOrgMembersRow
	direct   map[uuid.UUID]map[uuid.UUID]store.ListAccessDirectGrantsRow // cuenta → proyecto
	teams    map[uuid.UUID]map[uuid.UUID][]store.ListAccessTeamGrantsRow // cuenta → proyecto
	joins    map[uuid.UUID]map[uuid.UUID]time.Time                       // cuenta → proyecto (uuid.Nil: la organización)
	sponsors map[uuid.UUID]string
	duties   map[uuid.UUID][]string // cuenta → cargos (authz/cargos.go)
	ceiling  authz.Role             // rol máximo de los agentes en la organización; vacío: sin tope
	priv     store.OrgMemberPrivilege
}

// loadAccess lee la organización. only no nil: basta con lo de esa cuenta.
func loadAccess(ctx context.Context, q *store.Queries, org store.Organization, only *store.User) (*accessData, error) {
	d := &accessData{q: q, az: authz.New(q), org: org,
		members: map[uuid.UUID]store.ListOrgMembersRow{}, direct: map[uuid.UUID]map[uuid.UUID]store.ListAccessDirectGrantsRow{},
		teams: map[uuid.UUID]map[uuid.UUID][]store.ListAccessTeamGrantsRow{}, joins: map[uuid.UUID]map[uuid.UUID]time.Time{},
		sponsors: map[uuid.UUID]string{}, duties: map[uuid.UUID][]string{}}
	var err error
	if d.projects, err = q.ListProjects(ctx, org.ID); err != nil {
		return nil, err
	}
	members, err := q.ListOrgMembers(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	for _, m := range members {
		d.members[m.UserID] = m
	}
	direct, err := q.ListAccessDirectGrants(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	for _, g := range direct {
		if d.direct[g.UserID] == nil {
			d.direct[g.UserID] = map[uuid.UUID]store.ListAccessDirectGrantsRow{}
		}
		d.direct[g.UserID][g.ProjectID] = g
	}
	teams, err := q.ListAccessTeamGrants(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	for _, g := range teams {
		if d.teams[g.UserID] == nil {
			d.teams[g.UserID] = map[uuid.UUID][]store.ListAccessTeamGrantsRow{}
		}
		d.teams[g.UserID][g.ProjectID] = append(d.teams[g.UserID][g.ProjectID], g)
	}
	duties, err := q.ListOrgDuties(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	for _, x := range duties {
		d.duties[x.UserID] = append(d.duties[x.UserID], x.Duty)
	}
	if d.ceiling, err = d.az.AgentCeiling(ctx, org.ID); err != nil {
		return nil, err
	}
	if d.priv, err = authz.PrivilegesOf(ctx, q, org.ID); err != nil {
		return nil, err
	}
	joins, err := q.ListAccessLinkJoins(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	for _, j := range joins {
		if d.joins[j.UserID] == nil {
			d.joins[j.UserID] = map[uuid.UUID]time.Time{}
		}
		var p uuid.UUID
		if j.ProjectID != nil {
			p = *j.ProjectID
		}
		d.joins[j.UserID][p] = j.UsedAt.Time
	}
	if only != nil {
		d.accounts = []store.User{*only}
		return d, nil
	}
	if d.accounts, err = q.ListAccessAccounts(ctx, org.ID); err != nil {
		return nil, err
	}
	admins, err := q.ListActiveInstanceAdmins(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range admins {
		if slices.ContainsFunc(d.accounts, func(u store.User) bool { return u.ID == id }) {
			continue
		}
		u, err := q.GetUser(ctx, id)
		if err != nil {
			return nil, err
		}
		d.accounts = append(d.accounts, u)
	}
	return d, nil
}

// general es el contexto para preguntar qué puede otra cuenta: sin la red ni la sesión de quien mira.
func general(ctx context.Context) context.Context {
	return authz.WithoutSession(authz.WithoutOrigin(ctx))
}

func (d *accessData) responsible(ctx context.Context, u store.User) (string, error) {
	switch {
	case u.ResponsibleOrgID != nil && *u.ResponsibleOrgID == d.org.ID:
		return d.org.Slug, nil
	case u.ResponsibleOrgID != nil:
		return textos.OrgEOtraOrg.En(idioma.ES), nil
	case u.ResponsibleUserID == nil:
		return "", nil
	}
	if h, ok := d.sponsors[*u.ResponsibleUserID]; ok {
		return h, nil
	}
	p, err := d.q.GetUser(ctx, *u.ResponsibleUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	h := "@" + p.Handle
	d.sponsors[*u.ResponsibleUserID] = h
	return h, nil
}

func (d *accessData) row(ctx context.Context, u store.User, project string, sources []AccessSource) (AccessRow, error) {
	resp, err := d.responsible(ctx, u)
	return AccessRow{Org: d.org.Slug, Project: project, Account: u.Handle, Name: u.DisplayName, Kind: u.Kind, Responsible: resp, Sources: sources}, err
}

// verdict pone en la fila el rol de hoy: el que dice authz, y ninguno si la puerta de leer está cerrada.
func (d *accessData) verdict(ctx context.Context, u store.User, row *AccessRow, act authz.Action, res authz.Resource, role authz.Role) error {
	dec, err := d.az.Decide(ctx, authz.ActorOf(u), act, res)
	if err != nil {
		return err
	}
	if !dec.Allowed {
		role = authz.RoleNone
		if len(row.Sources) > 0 {
			row.note(func(ctx context.Context) string {
				return textos.OrgEHoyNoEntra.T(ctx, authz.ReasonLabelIn(ctx, dec.Reason))
			})
		}
	}
	row.Role = string(role)
	top := authz.RoleNone
	for _, s := range row.Sources {
		top = authz.MaxRole(top, authz.Role(s.Role))
	}
	if dec.Allowed && u.Kind == "agent" && u.ResponsibleUserID != nil && top.Rank() > role.Rank() {
		who := *row
		row.note(func(ctx context.Context) string { return textos.OrgEAgenteNoPasa.T(ctx, who.ResponsibleIn(ctx)) })
	}
	// El tope pesa sobre la credencial con la que actúa (authz/tope_agentes.go): se enseña lo que de verdad puede.
	if u.Kind == "agent" && d.ceiling != authz.RoleNone && role != authz.RoleNone && !d.ceiling.AtLeast(role) {
		row.Role = string(d.ceiling)
		ceiling, had := d.ceiling, role
		row.note(func(ctx context.Context) string {
			return textos.OrgETopeDeAgentes.T(ctx, strings.ToLower(ceiling.LabelIn(ctx)), strings.ToLower(had.LabelIn(ctx)))
		})
	}
	return nil
}

// dutyNotes dice qué suma cada cargo. No es un rol: no cambia el rol de hoy.
var dutyNotes = map[string]idioma.Texto{
	authz.DutySecurity: textos.OrgECargoSeguridad,
	authz.DutyBilling:  textos.OrgECargoFacturacion,
}

// orgRow es lo de la cuenta en la organización como tal; ok falso si no tiene nada que contar.
func (d *accessData) orgRow(ctx context.Context, u store.User) (AccessRow, bool, error) {
	ctx = general(ctx)
	var sources []AccessSource
	var notes []func(context.Context) string
	if m, is := d.members[u.ID]; is {
		s := AccessSource{Kind: AccessFromOrg, Role: m.Role, Directory: m.FromDirectory}
		if at, ok := d.joins[u.ID][uuid.Nil]; ok {
			s.JoinedBy = &at
		}
		sources = append(sources, s)
		if m.OwnerPending {
			notes = append(notes, textos.OrgEOwnerPropuesta.T)
		}
	}
	if u.IsInstanceAdmin {
		sources = append(sources, AccessSource{Kind: AccessFromInstance, Role: string(authz.RoleOwner)})
	}
	ownAgent := u.Kind == "agent" && u.ResponsibleOrgID != nil && *u.ResponsibleOrgID == d.org.ID
	if len(sources) == 0 && !ownAgent {
		return AccessRow{}, false, nil
	}
	row, err := d.row(ctx, u, "", sources)
	if err != nil {
		return row, false, err
	}
	if len(sources) == 0 {
		row.Sources = []AccessSource{}
		row.note(textos.OrgEAgenteSinPertenencia.T)
		return row, true, nil
	}
	for _, duty := range d.duties[u.ID] {
		if n, ok := dutyNotes[duty]; ok {
			notes = append(notes, n.T)
		}
	}
	for _, n := range notes {
		row.note(n)
	}
	role, err := d.az.OrgRole(ctx, authz.ActorOf(u), d.org.ID)
	if err != nil {
		return row, false, err
	}
	return row, true, d.verdict(ctx, u, &row, authz.OrgRead, authz.OrgRes(d.org.ID), role)
}

// sources son las fuentes de la cuenta en el proyecto. El piso de lector de un proyecto público no es una fuente.
func (d *accessData) sources(u store.User, p store.Project) []AccessSource {
	var out []AccessSource
	if u.IsInstanceAdmin {
		out = append(out, AccessSource{Kind: AccessFromInstance, Role: string(authz.RoleOwner)})
	}
	if m, is := d.members[u.ID]; is {
		// El rol de la organización vale en lo público e interno; el de dueña, en todo (authz.ownProjectRole).
		if m.Role == string(authz.RoleOwner) || p.Visibility != authz.VisPrivate && p.JigdDoubtMs == nil {
			s := AccessSource{Kind: AccessFromOrg, Role: string(authz.BaseRole(d.priv, authz.Role(m.Role))), Directory: m.FromDirectory}
			if at, ok := d.joins[u.ID][uuid.Nil]; ok {
				s.JoinedBy = &at
			}
			out = append(out, s)
		}
	}
	if g, is := d.direct[u.ID][p.ID]; is {
		s := AccessSource{Kind: AccessFromProject, Role: g.Role, GrantedBy: g.GrantedBy, ExpiresAt: instant(g.ExpiresAt), Then: g.NextRole}
		if s.ExpiresAt == nil {
			s.Then = ""
		}
		if g.CustomName != "" {
			s.CustomRole, s.Adds = g.CustomName, g.CustomPermissions
		}
		if at, ok := d.joins[u.ID][p.ID]; ok {
			s.JoinedBy = &at
		}
		out = append(out, s)
	}
	for _, g := range d.teams[u.ID][p.ID] {
		s := AccessSource{Kind: AccessFromTeam, Role: g.Role, Team: g.TeamSlug, Directory: g.FromDirectory}
		if g.MemberSlug != g.TeamSlug {
			s.ViaTeam = g.MemberSlug
		}
		if g.CustomName != "" {
			s.CustomRole, s.Adds = g.CustomName, g.CustomPermissions
		}
		out = append(out, s)
	}
	return out
}

func (d *accessData) projectRow(ctx context.Context, u store.User, p store.Project) (AccessRow, bool, error) {
	sources := d.sources(u, p)
	if len(sources) == 0 {
		return AccessRow{}, false, nil
	}
	ctx = general(ctx)
	row, err := d.row(ctx, u, p.Slug, sources)
	if err != nil {
		return row, false, err
	}
	res := authz.ProjectRes(p)
	role, err := d.az.ProjectRole(ctx, authz.ActorOf(u), res)
	if err != nil {
		return row, false, err
	}
	if err := d.verdict(ctx, u, &row, authz.ProjectRead, res, role); err != nil {
		return row, false, err
	}
	// Los roles propios no cambian el rol: suman permisos sueltos. Se cuentan los que authz le da hoy.
	var extra []string
	var extraPerms []authz.Action
	for _, s := range sources {
		for _, perm := range s.Adds {
			label := strings.ToLower(authz.ActionLabelIn(ctx, authz.Action(perm)))
			if row.Role == "" || authz.Role(row.Role).AtLeast(authz.NeedsOf(authz.Action(perm)).Role) || slices.Contains(extra, label) {
				continue
			}
			if u.Kind == "agent" && d.ceiling != authz.RoleNone && !d.ceiling.AtLeast(authz.NeedsOf(authz.Action(perm)).Role) {
				continue
			}
			held, err := d.az.Holds(ctx, authz.ActorOf(u), authz.Action(perm), res)
			if err != nil {
				return row, false, err
			}
			if held {
				extra = append(extra, label)
				extraPerms = append(extraPerms, authz.Action(perm))
			}
		}
	}
	if len(extra) > 0 {
		perms := extraPerms
		row.note(func(ctx context.Context) string {
			var labels []string
			for _, perm := range perms {
				labels = append(labels, strings.ToLower(authz.ActionLabelIn(ctx, perm)))
			}
			return textos.OrgEAdemasPorRolPropio.T(ctx, strings.Join(labels, ", "))
		})
	}
	return row, true, nil
}

// everything son las filas de una cuenta: la organización y cada proyecto donde tiene algo.
func (d *accessData) everything(ctx context.Context, u store.User, keep func(store.Project) bool, out *AccessReport) error {
	for _, p := range d.projects {
		if !keep(p) {
			continue
		}
		row, ok, err := d.projectRow(ctx, u, p)
		if err != nil {
			return err
		}
		if ok && !out.add(row) {
			return nil
		}
	}
	return nil
}

func instant(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func projectSlugs(ids []uuid.UUID, projects []store.Project) []string {
	var out []string
	for _, id := range ids {
		if i := slices.IndexFunc(projects, func(p store.Project) bool { return p.ID == id }); i >= 0 {
			out = append(out, projects[i].Slug)
		} else {
			out = append(out, textos.OrgEOtraOrgEntre.En(idioma.ES))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (d *accessData) pending(ctx context.Context, keep func(project *uuid.UUID, account string) bool) ([]AccessPending, error) {
	out := []AccessPending{}
	slug := func(id *uuid.UUID) string {
		if id == nil {
			return ""
		}
		if i := slices.IndexFunc(d.projects, func(p store.Project) bool { return p.ID == *id }); i >= 0 {
			return d.projects[i].Slug
		}
		return ""
	}
	links, err := d.q.ListAccessPendingLinks(ctx, d.org.ID)
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		if keep(l.ProjectID, "") {
			out = append(out, AccessPending{Project: slug(l.ProjectID), Role: l.Role, CreatedBy: l.CreatedHandle, Note: l.Note,
				UsesLeft: int(l.MaxUses - l.Uses), ExpiresAt: l.ExpiresAt.Time.UTC(), Until: instant(l.AccessExpiresAt)})
		}
	}
	invites, err := d.q.ListAccessPendingInvites(ctx, d.org.ID)
	if err != nil {
		return nil, err
	}
	for _, i := range invites {
		if keep(i.ProjectID, i.Handle) {
			out = append(out, AccessPending{Project: slug(i.ProjectID), Role: i.Role, Account: i.Handle,
				ExpiresAt: i.ExpiresAt.Time.UTC(), Until: instant(i.AccessExpiresAt)})
		}
	}
	return out, nil
}

// orgCredentials son las credenciales que la organización administra o instaló, con su último uso según la base.
func orgCredentials(ctx context.Context, q *store.Queries, org uuid.UUID, projects []store.Project) ([]AccessCredential, error) {
	out := []AccessCredential{}
	agents, err := q.ListAccessAgentCredentials(ctx, org)
	if err != nil {
		return nil, err
	}
	for _, c := range agents {
		kind := CredentialToken
		if c.Kind == CredentialSession {
			kind = CredentialSession
		}
		out = append(out, AccessCredential{Kind: kind, ID: c.ID.String(), Name: c.Name, Account: c.Handle, Projects: projectSlugs(c.ProjectIds, projects),
			CreatedAt: c.CreatedAt.Time.UTC(), LastUsed: instant(c.LastUsedAt), Pending: c.Pendiente})
	}
	ci, err := q.ListAccessCIPolicies(ctx, org)
	if err != nil {
		return nil, err
	}
	for _, c := range ci {
		var ids []uuid.UUID
		if c.ProjectID != nil {
			ids = []uuid.UUID{*c.ProjectID}
		}
		out = append(out, AccessCredential{Kind: CredentialCI, ID: c.ID.String(), Name: c.Name, Account: c.Handle, Projects: projectSlugs(ids, projects),
			CreatedAt: c.CreatedAt.Time.UTC(), LastUsed: instant(c.LastUsedAt), ExpiresAt: instant(c.ExpiresAt), Pending: c.Pendiente})
	}
	apps, err := q.ListAccessApps(ctx, org)
	if err != nil {
		return nil, err
	}
	for _, a := range apps {
		out = append(out, AccessCredential{Kind: CredentialApp, ID: a.AppID.String(), Name: a.Name, Projects: projectSlugs(a.ProjectIds, projects),
			CreatedAt: a.CreatedAt.Time.UTC(), LastUsed: instant(a.LastUsedAt)})
	}
	runners, err := q.ListAccessRunners(ctx, org)
	if err != nil {
		return nil, err
	}
	for _, r := range runners {
		out = append(out, AccessCredential{Kind: CredentialRunner, ID: r.ID.String(), Name: r.Name, Account: r.Handle,
			CreatedAt: r.CreatedAt.Time.UTC(), LastUsed: instant(r.LastSeenAt)})
	}
	scim, err := q.ListAccessScimTokens(ctx, org)
	if err != nil {
		return nil, err
	}
	for _, t := range scim {
		out = append(out, AccessCredential{Kind: CredentialSCIM, ID: t.ID.String(), Name: t.Name, Account: t.Handle,
			CreatedAt: t.CreatedAt.Time.UTC(), LastUsed: instant(t.LastUsedAt), ExpiresAt: instant(t.ExpiresAt)})
	}
	return out, nil
}

// ReportFilter acota el informe de una organización a un proyecto o a una cuenta (no los dos a la vez).
type ReportFilter struct{ Project, Account string }

// OrgAccessReport es el informe de la organización. Sin filtro: cada cuenta en la organización y cada rol dado en un
// proyecto. Con proyecto: todos los que pueden algo en él. Con cuenta: todo lo de esa cuenta.
func (s *Service) OrgAccessReport(ctx context.Context, c Caller, org store.Organization, f ReportFilter) (AccessReport, error) {
	out := emptyReport()
	if err := s.must(ctx, c, authz.OrgAccessReport, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return out, err
	}
	// Un token acotado a unos proyectos no saca el informe de toda la organización.
	if c.Actor.Token.ProjectBounded(org.ID) {
		return out, s.denied(ctx, c, &org.ID, authz.OrgAccessReport, "org", org.Slug)
	}
	f.Project, f.Account = strings.TrimSpace(f.Project), strings.TrimPrefix(strings.ToLower(strings.TrimSpace(f.Account)), "@")
	if f.Project != "" && f.Account != "" {
		return out, errFijo(KindInvalid, textos.OrgEFiltraUno)
	}
	out.Org, out.Project, out.Account = org.Slug, f.Project, f.Account
	err := s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
		d, err := loadAccess(ctx, q, org, nil)
		if err != nil {
			return err
		}
		switch {
		case f.Project != "":
			i := slices.IndexFunc(d.projects, func(p store.Project) bool { return p.Slug == f.Project })
			if i < 0 {
				return errFijo(KindNotFound, textos.OrgEOrgSinProyecto)
			}
			return d.projectReport(ctx, d.projects[i], &out)
		case f.Account != "":
			i := slices.IndexFunc(d.accounts, func(u store.User) bool { return u.Handle == f.Account })
			if i < 0 {
				return errFijo(KindNotFound, textos.OrgECuentaSinNada)
			}
			u := d.accounts[i]
			if row, ok, err := d.orgRow(ctx, u); err != nil {
				return err
			} else if ok {
				out.add(row)
			}
			if err := d.everything(ctx, u, func(store.Project) bool { return true }, &out); err != nil {
				return err
			}
			if out.Pending, err = d.pending(ctx, func(_ *uuid.UUID, account string) bool { return account == f.Account }); err != nil {
				return err
			}
			all, err := orgCredentials(ctx, q, org.ID, d.projects)
			out.Credentials = slices.DeleteFunc(all, func(x AccessCredential) bool { return x.Account != f.Account })
			return err
		}
		for _, u := range d.accounts {
			if row, ok, err := d.orgRow(ctx, u); err != nil {
				return err
			} else if ok && !out.add(row) {
				break
			}
			explicit := func(p store.Project) bool {
				_, direct := d.direct[u.ID][p.ID]
				return direct || len(d.teams[u.ID][p.ID]) > 0
			}
			if err := d.everything(ctx, u, explicit, &out); err != nil {
				return err
			}
		}
		if out.Pending, err = d.pending(ctx, func(*uuid.UUID, string) bool { return true }); err != nil {
			return err
		}
		out.Credentials, err = orgCredentials(ctx, q, org.ID, d.projects)
		return err
	})
	return out, err
}

// projectReport llena out con todos los que pueden algo en p.
func (d *accessData) projectReport(ctx context.Context, p store.Project, out *AccessReport) (err error) {
	out.Public = p.Visibility == authz.VisPublic && p.JigdDoubtMs == nil
	for _, u := range d.accounts {
		row, ok, err := d.projectRow(ctx, u, p)
		if err != nil {
			return err
		}
		if ok && !out.add(row) {
			break
		}
	}
	out.Pending, err = d.pending(ctx, func(project *uuid.UUID, _ string) bool { return project != nil && *project == p.ID })
	return err
}

// ProjectAccessReport es el informe de un proyecto, para quien lo administra.
func (s *Service) ProjectAccessReport(ctx context.Context, c Caller, org store.Organization, p store.Project) (AccessReport, error) {
	out := emptyReport()
	if err := s.must(ctx, c, authz.ProjectAccessReport, authz.ProjectRes(p), &p.OrgID, "project", p.Slug); err != nil {
		return out, err
	}
	out.Org, out.Project = org.Slug, p.Slug
	err := s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
		d, err := loadAccess(ctx, q, org, nil)
		if err != nil {
			return err
		}
		return d.projectReport(ctx, p, &out)
	})
	return out, err
}

// MyAccess es lo propio de target: la cuenta que pregunta o un agente del que responde. Cruza organizaciones, y de cada una
// solo sale lo que esta petición puede abrir (su red, su sesión y el alcance de su token); lo demás se cuenta en Hidden.
func (s *Service) MyAccess(ctx context.Context, c Caller, target store.User) (AccessReport, error) {
	out := emptyReport()
	self := target.ID == c.Actor.ID
	if c.Actor.IsAnonymous() || !s.az.Can(ctx, c.Actor, authz.UserRead, authz.UserRes(c.Actor.ID)) {
		return out, s.denied(ctx, c, nil, authz.UserRead, "user", target.Handle)
	}
	if !self {
		ok, err := s.az.RespondsFor(ctx, c.Actor.ID, target)
		if err != nil {
			return out, err
		}
		if !ok || !c.Actor.IsHuman() {
			return out, errFijo(KindNotFound, textos.OrgECuentaNoRespondes)
		}
	}
	out.Account = target.Handle
	all := rls.Maintenance(ctx, "quién puede qué: lo propio en todas las organizaciones; cada consulta filtra por la cuenta") // idioma: no
	orgs, err := s.q.ListOrgsForUser(all, target.ID)
	if err != nil {
		return out, err
	}
	var ids []uuid.UUID
	for _, o := range orgs {
		ids = append(ids, o.ID)
	}
	grants, err := s.q.ListProjectAccessOfUser(all, &target.ID)
	if err != nil {
		return out, err
	}
	for _, g := range grants {
		p, err := s.q.GetProjectByID(all, g.ProjectID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return out, err
		}
		if !slices.Contains(ids, p.OrgID) {
			ids = append(ids, p.OrgID)
		}
	}
	for _, id := range ids {
		if authz.Narrowed(ctx, c.Actor.ID) {
			if session, _ := authz.SSOSessionFrom(ctx); session.OrgID != id {
				continue
			}
		}
		org, err := s.q.GetOrg(all, id)
		if err != nil {
			return out, err
		}
		err = s.txIn(ctx, &org.ID, func(in context.Context, q *store.Queries) error {
			d, err := loadAccess(in, q, org, &target)
			if err != nil {
				return err
			}
			az := authz.New(q)
			if row, ok, err := d.orgRow(in, target); err != nil {
				return err
			} else if ok {
				if az.Can(in, c.Actor, authz.OrgRead, authz.OrgRes(org.ID)) {
					out.add(row)
				} else {
					out.Hidden++
				}
			}
			return d.everything(in, target, func(p store.Project) bool {
				if len(d.sources(target, p)) == 0 {
					return false
				}
				if az.Can(in, c.Actor, authz.ProjectRead, authz.ProjectRes(p)) {
					return true
				}
				out.Hidden++
				return false
			}, &out)
		})
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// LogAccessExport deja constancia de que alguien descargó un informe de una organización o de un proyecto.
func (s *Service) LogAccessExport(ctx context.Context, c Caller, org uuid.UUID, kind, id, format string, rows int) error {
	return s.txIn(ctx, &org, func(ctx context.Context, q *store.Queries) error {
		return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.AccessReportExported, ResourceKind: kind, ResourceID: id, IP: c.IP,
			Detail: map[string]any{"formato": format, "filas": rows}}.By(c.Actor))
	})
}

var accessCSVHeader = []string{"seccion", "cuenta", "nombre", "tipo", "responsable", "organizacion", "proyecto", "rol_hoy", "origen", "rol_del_origen", "caduca_utc", "ultimo_uso_utc", "nota"}

func stamp(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// WriteCSV escribe el informe en una tabla: una línea por cada origen de cada permiso, y después lo pendiente y las
// credenciales.
func (r AccessReport) WriteCSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	line := func(cells ...string) {
		for i := range cells {
			cells[i] = hojacsv.Celda(cells[i])
		}
		_ = cw.Write(cells)
	}
	_ = cw.Write(accessCSVHeader)
	for _, row := range r.Rows {
		note := strings.Join(row.Notes, " ")
		if len(row.Sources) == 0 {
			line("permiso", row.Account, row.Name, row.Kind, row.Responsible, row.Org, row.Project, row.Role, "", "", "", "", note)
		}
		for _, s := range row.Sources {
			line("permiso", row.Account, row.Name, row.Kind, row.Responsible, row.Org, row.Project, row.Role, s.Text(), s.Role, stamp(s.ExpiresAt), "", note)
		}
	}
	for _, p := range r.Pending {
		origin := "enlace de invitación sin usar" // idioma: no (la descarga)
		if p.Account != "" {
			origin = "invitación sin contestar" // idioma: no (la descarga)
		}
		line("pendiente", p.Account, "", "", "", r.Org, p.Project, "", origin, p.Role, stamp(&p.ExpiresAt), "", p.Note)
	}
	for _, c := range r.Credentials {
		note := ""
		if c.Pending {
			note = "Espera aprobación de la organización: todavía no entra." // idioma: no (la descarga)
		}
		line("credencial", c.Account, c.Name, c.Kind, "", r.Org, strings.Join(c.Projects, " "), "", "", "", stamp(c.ExpiresAt), stamp(c.LastUsed), note)
	}
	cw.Flush()
	return cw.Error()
}
