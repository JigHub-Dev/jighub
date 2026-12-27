package autoria

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/nombres"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Acciones de auditoría.
const (
	AuditNameLinked   = "authorship.name_linked"
	AuditNameUnlinked = "authorship.name_unlinked"
	AuditDisowned     = "authorship.email_disowned"
	AuditRestored     = "authorship.email_restored"
)

// Error es un fallo que se le dice tal cual a quien lo pidió.
type Error struct {
	Msg string
	// said es Msg en el idioma de quien lo lee (In); nil si Msg ya es lo que hay que enseñar.
	said func(context.Context) string
}

// In es Msg en el idioma de ctx.
func (e *Error) In(ctx context.Context) string {
	if e.said == nil {
		return e.Msg
	}
	return e.said(ctx)
}

func (e *Error) Error() string { return e.Msg }

func fail(said func(context.Context) string) error {
	return &Error{Msg: said(idioma.Con(context.Background(), "es")), said: said}
}

var (
	nameRE   = nombres.Nueva(`^[\p{L}\p{N}][\p{L}\p{M}\p{N}._-]*$`, 64)
	reserved = []string{"git", "git-push", "jig", "jigd", "jighub", "import", "local", "system"}
)

// Service es lo que una persona cambia de su autoría. Cada cambio queda en la auditoría, en la misma transacción.
type Service struct {
	Pool  *pgxpool.Pool
	Q     store.Querier
	Authz *authz.Authorizer
}

// Caller es quién pide el cambio y desde dónde.
type Caller struct {
	Actor authz.Actor
	IP    string
}

// Panel es lo que una persona ve de su autoría.
type Panel struct {
	Orgs       []OrgNombres  // las que administra
	Vinculados []OrgVinculos // los vínculos que puede ver
	Emails     []store.ListVerifiedEmailAuthorshipRow
}

// OrgNombres es lo que se puede vincular en una organización.
type OrgNombres struct {
	Org     store.Organization
	Targets []store.User // ella y los agentes a los que puede vincular un nombre en esta organización
	Sueltos []Suelto
}

// OrgVinculos son los vínculos de una organización.
type OrgVinculos struct {
	ID    uuid.UUID
	Slug  string
	Name  string
	Links []store.ListNameLinksForRow
}

// Suelto es un nombre de los troncos de una organización que todavía no está vinculado en ella.
type Suelto = store.ListUnlinkedNamesRow

// Sueltos son los nombres sin vincular de esas organizaciones, de los usados hace menos a los usados hace más. Sale del índice
// del tronco (no se lee jig). No comprueba permisos: eso es de quien llama.
func (s *Service) Sueltos(ctx context.Context, orgs []uuid.UUID) ([]Suelto, error) {
	if len(orgs) == 0 {
		return nil, nil
	}
	rows, err := s.Q.ListUnlinkedNames(ctx, orgs)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(rows, func(r Suelto) bool { return !vinculable(r.Name) }), nil
}

func vinculable(name string) bool {
	return nameRE.MatchString(name) && !slices.Contains(reserved, name)
}

// owned son las organizaciones que u administra por ser su dueña; administrar la instalación no suma las ajenas.
func (s *Service) owned(ctx context.Context, u store.User) ([]store.Organization, error) {
	actor := authz.ActorOf(u)
	rows, err := s.Q.ListOrgsForUser(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	var out []store.Organization
	for _, o := range rows {
		if authz.Role(o.Role) == authz.RoleOwner && !actor.IsAnonymous() {
			out = append(out, store.Organization{ID: o.ID, Slug: o.Slug, Name: o.Name})
		}
	}
	return out, nil
}

// Panel reúne los nombres por vincular, los vínculos y los correos de u.
func (s *Service) Panel(ctx context.Context, u store.User) (Panel, error) {
	var p Panel
	orgs, err := s.owned(ctx, u)
	if err != nil {
		return p, err
	}
	ids := make([]uuid.UUID, len(orgs))
	for i, o := range orgs {
		ids[i] = o.ID
	}
	mine, err := s.Q.ListAgentsOfUser(ctx, &u.ID)
	if err != nil {
		return p, err
	}
	mine = append([]store.User{u}, mine...)
	var orgAgents []store.User
	if len(ids) > 0 {
		if orgAgents, err = s.Q.ListAgentsOfOrgs(ctx, ids); err != nil {
			return p, err
		}
	}
	sueltos, err := s.Sueltos(ctx, ids)
	if err != nil {
		return p, err
	}
	p.Orgs = make([]OrgNombres, len(orgs))
	at := map[uuid.UUID]int{}
	for i, o := range orgs {
		p.Orgs[i] = OrgNombres{Org: o, Targets: slices.Clone(mine)}
		at[o.ID] = i
	}
	for _, a := range orgAgents {
		if i, ok := at[*a.ResponsibleOrgID]; ok {
			p.Orgs[i].Targets = append(p.Orgs[i].Targets, a)
		}
	}
	for _, r := range sueltos {
		i := at[r.OrgID]
		p.Orgs[i].Sueltos = append(p.Orgs[i].Sueltos, r)
	}
	links, err := s.Q.ListNameLinksFor(ctx, store.ListNameLinksForParams{ViewerID: u.ID, OwnedOrgs: ids})
	if err != nil {
		return p, err
	}
	for _, l := range links { // vienen ordenados por organización
		if n := len(p.Vinculados); n == 0 || p.Vinculados[n-1].ID != l.OrgID {
			p.Vinculados = append(p.Vinculados, OrgVinculos{ID: l.OrgID, Slug: l.OrgSlug, Name: l.OrgName})
		}
		g := &p.Vinculados[len(p.Vinculados)-1]
		g.Links = append(g.Links, l)
	}
	p.Emails, err = s.Q.ListVerifiedEmailAuthorship(ctx, u.ID)
	return p, err
}

// Link vincula un nombre escrito a mano, aunque todavía no haya entrado nada con él. Las reglas de quién y con qué cuenta son
// las de LinkMany.
func (s *Service) Link(ctx context.Context, c Caller, org uuid.UUID, name string, target uuid.UUID) error {
	u, err := s.target(ctx, c, org, target)
	if err != nil {
		return err
	}
	name = normal(name)
	if !nameRE.MatchString(name) {
		return fail(textos.RevisionTroncoVinculoNombre.T)
	}
	if slices.Contains(reserved, name) {
		return fail(func(ctx context.Context) string { return textos.RevisionTroncoVinculoReservado.T(ctx, name) })
	}
	return s.link(ctx, c, org, []string{name}, u,
		func(ctx context.Context) string { return textos.RevisionTroncoVinculoYa.T(ctx, name) })
}

// LinkMany vincula de una vez nombres sin vincular de los troncos de la organización con la cuenta de quien lo pide o de un
// agente del que responde (él o la organización). Comprueba cada nombre: si alguno no está entre los sueltos (de otra
// organización, ya vinculado, o que solo viene de git) no se vincula ninguno. Devuelve cuántos vinculó.
func (s *Service) LinkMany(ctx context.Context, c Caller, org uuid.UUID, names []string, target uuid.UUID) (int, error) {
	u, err := s.target(ctx, c, org, target)
	if err != nil {
		return 0, err
	}
	if names = unique(names); len(names) == 0 {
		return 0, fail(textos.RevisionTroncoVinculoMarca.T)
	}
	sueltos, err := s.Sueltos(ctx, []uuid.UUID{org})
	if err != nil {
		return 0, err
	}
	free := make(map[string]bool, len(sueltos))
	for _, r := range sueltos {
		free[r.Name] = true
	}
	var bad []string
	for _, n := range names {
		if !free[n] {
			bad = append(bad, n)
		}
	}
	if len(bad) > 0 {
		return 0, fail(func(ctx context.Context) string {
			return textos.RevisionTroncoVinculoNoSueltos.T(ctx, quoted(ctx, bad))
		})
	}
	err = s.link(ctx, c, org, names, u, textos.RevisionTroncoVinculoRecienHecho.T)
	if err != nil {
		return 0, err
	}
	return len(names), nil
}

// target comprueba que quien lo pide es una persona que administra la organización (es quien responde por lo que entra en sus
// proyectos) y que puede vincular nombres con esa cuenta.
func (s *Service) target(ctx context.Context, c Caller, org, target uuid.UUID) (store.User, error) {
	var none store.User
	if err := s.person(c); err != nil {
		return none, err
	}
	role, err := s.Authz.OrgRole(ctx, c.Actor, org)
	if err != nil {
		return none, err
	}
	if role != authz.RoleOwner {
		return none, fail(textos.RevisionTroncoVinculoSoloAdmin.T)
	}
	u, err := s.Q.GetUser(ctx, target)
	if errors.Is(err, pgx.ErrNoRows) {
		return none, fail(textos.RevisionTroncoVinculoSinCuenta.T)
	} else if err != nil {
		return none, err
	}
	switch {
	case u.ID == c.Actor.ID:
	case u.Kind == "agent" && u.ResponsibleUserID != nil && *u.ResponsibleUserID == c.Actor.ID:
	case u.Kind == "agent" && u.ResponsibleOrgID != nil && *u.ResponsibleOrgID == org:
	default:
		return none, fail(textos.RevisionTroncoVinculoCuentaAjena.T)
	}
	return u, nil
}

// link crea los vínculos, todos o ninguno, con una entrada de auditoría por nombre (se busca y se deshace por nombre).
func (s *Service) link(ctx context.Context, c Caller, org uuid.UUID, names []string, u store.User, taken func(context.Context) string) error {
	return s.tx(ctx, org, func(q *store.Queries) error {
		n, err := q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: org, Names: names, UserID: u.ID, CreatedBy: c.Actor.ID})
		if err != nil {
			return err
		}
		if int(n) != len(names) {
			return fail(taken)
		}
		items := make([]audit.Item, len(names))
		for i, name := range names {
			items[i] = audit.Item{ResourceID: name, Detail: map[string]any{"cuenta": u.Handle}}
		}
		return audit.WriteEach(ctx, q, audit.Event{OrgID: &org, Action: AuditNameLinked, ResourceKind: "jig_name", IP: c.IP}.By(c.Actor), items)
	})
}

// Unlink quita vínculos de una organización, todos o ninguno. Puede quien administra la organización y también la persona
// vinculada (o quien responde por el agente). Devuelve cuántos quitó.
func (s *Service) Unlink(ctx context.Context, c Caller, org uuid.UUID, names []string) (int, error) {
	if err := s.person(c); err != nil {
		return 0, err
	}
	if names = unique(names); len(names) == 0 {
		return 0, fail(textos.RevisionTroncoVinculoMarca.T)
	}
	gone := fail(textos.RevisionTroncoVinculoNoExiste.T)
	if len(names) > 1 {
		gone = fail(textos.RevisionTroncoVinculoNoExisteAlguno.T)
	}
	links, err := s.Q.ListNameLinksByName(ctx, store.ListNameLinksByNameParams{OrgID: org, Names: names})
	if err != nil {
		return 0, err
	}
	role, err := s.Authz.OrgRole(ctx, c.Actor, org)
	if err != nil {
		return 0, err
	}
	items := make([]audit.Item, 0, len(names))
	for _, l := range links {
		if role != authz.RoleOwner && l.UserID != c.Actor.ID && (l.ResponsibleUserID == nil || *l.ResponsibleUserID != c.Actor.ID) {
			return 0, gone // no se dice que existe a quien no puede tocarlo
		}
		items = append(items, audit.Item{ResourceID: l.Name, Detail: map[string]any{"cuenta": l.Handle}})
	}
	if len(items) != len(names) {
		return 0, gone
	}
	err = s.tx(ctx, org, func(q *store.Queries) error {
		n, err := q.DeleteNameLinks(ctx, store.DeleteNameLinksParams{OrgID: org, Names: names})
		if err != nil {
			return err
		}
		if int(n) != len(names) {
			return gone
		}
		return audit.WriteEach(ctx, q, audit.Event{OrgID: &org, Action: AuditNameUnlinked, ResourceKind: "jig_name", IP: c.IP}.By(c.Actor), items)
	})
	if err != nil {
		return 0, err
	}
	return len(names), nil
}

func normal(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// unique normaliza los nombres y quita vacíos y repetidos.
func unique(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n = normal(n); n != "" {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// quoted nombra hasta cinco y dice cuántos más hay.
func quoted(ctx context.Context, names []string) string {
	shown := names[:min(len(names), 5)]
	out := "«" + strings.Join(shown, "», «") + "»"
	if rest := len(names) - len(shown); rest > 0 {
		return textos.RevisionTroncoVinculoYMas.T(ctx, out, rest)
	}
	return out
}

// SetOwn dice si los cambios importados con un correo verificado de la persona son suyos (lo son mientras no diga que no).
func (s *Service) SetOwn(ctx context.Context, c Caller, email string, own bool) error {
	if err := s.person(c); err != nil {
		return err
	}
	email = strings.ToLower(strings.TrimSpace(email))
	emails, err := s.Q.ListVerifiedEmailAuthorship(ctx, c.Actor.ID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(emails, func(e store.ListVerifiedEmailAuthorshipRow) bool { return e.Email == email }) {
		return fail(textos.RevisionTroncoVinculoCorreo.T)
	}
	return s.tx(ctx, uuid.Nil, func(q *store.Queries) error {
		action := AuditRestored
		if own {
			if _, err := q.RestoreEmailAuthorship(ctx, store.RestoreEmailAuthorshipParams{UserID: c.Actor.ID, Email: email}); err != nil {
				return err
			}
		} else {
			action = AuditDisowned
			if err := q.DisownEmailAuthorship(ctx, store.DisownEmailAuthorshipParams{UserID: c.Actor.ID, Email: email}); err != nil {
				return err
			}
		}
		// El correo no va a la auditoría: basta con que fue la propia persona.
		return audit.Write(ctx, q, audit.Event{Action: action, ResourceKind: "user", ResourceID: c.Actor.ID.String(), IP: c.IP}.By(c.Actor))
	})
}

// person exige una persona con sesión: ni agentes ni tokens cambian de quién es un cambio.
func (s *Service) person(c Caller) error {
	if !c.Actor.IsHuman() || c.Actor.Token != nil || c.Actor.Disabled {
		return fail(textos.RevisionTroncoVinculoSoloPersona.T)
	}
	return nil
}

func (s *Service) tx(ctx context.Context, org uuid.UUID, fn func(q *store.Queries) error) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if org != uuid.Nil {
		if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", org.String()); err != nil {
			return err
		}
	}
	if err := fn(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
