package community

// La página de una organización: qué hace (descripción, sitio y enlaces) y quién está. La web y /api/v1 usan lo mismo, para
// que ninguna de las dos enseñe a alguien que la otra esconde.

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxOrgDescription es el largo de la descripción de una organización.
const MaxOrgDescription = 280

// OrgAbout es qué hace una organización, como lo cuentan sus dueños.
type OrgAbout struct {
	Description string
	Website     string
	Links       []Link
}

// CleanOrgAbout valida todo antes de guardar nada. El sitio puede ir vacío; los pares de enlace vacíos se saltan.
func CleanOrgAbout(description, website string, labels, urls []string) (OrgAbout, error) {
	a := OrgAbout{Description: strings.Join(strings.Fields(description), " ")}
	if utf8.RuneCountInString(a.Description) > MaxOrgDescription || hasControl(a.Description) {
		return OrgAbout{}, campoerr.Con(userError{textos.ComunidadDominioOrgDescripcion}, campoerr.Dato{Field: "description", Max: MaxOrgDescription})
	}
	if strings.TrimSpace(website) != "" {
		l, err := CleanLink(siteLabel, website)
		if err != nil {
			return OrgAbout{}, campoerr.Con(err, campoerr.Dato{Field: "website", Expected: "una dirección web"}) // idioma: no
		}
		a.Website = l.URL
	}
	var err error
	a.Links, err = CleanLinks(labels, urls)
	return a, campoerr.Con(err, campoerr.Dato{Field: "links", Expected: "cada uno con su dirección web en url y su nombre en label", Max: MaxProfileLinks}) // idioma: no
}

// OrgLinks son los enlaces de una organización en su orden.
func (s *Service) OrgLinks(ctx context.Context, orgID uuid.UUID) ([]Link, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT label, url FROM org_links WHERE org_id = $1 ORDER BY position`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Link
	for rows.Next() {
		var l Link
		if err := rows.Scan(&l.Label, &l.URL); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetOrgAbout reemplaza la descripción, el sitio y los enlaces (ya validados con CleanOrgAbout). Quién puede lo decide quien
// llama.
func (s *Service) SetOrgAbout(ctx context.Context, orgID uuid.UUID, a OrgAbout) error {
	return setOrgAbout(ctx, s.pool, orgID, a)
}

// OrgPageWrite es lo que cambia de la página de una organización; nil: se queda como está.
type OrgPageWrite struct {
	About        *OrgAbout
	Contact      *OrgContact
	MemberReadme *string
	Readme       *string
	Pins         *[]uuid.UUID
}

// SetOrgPage guarda todo lo que venga en una sola transacción. El permiso y la validación son de quien llama.
func (s *Service) SetOrgPage(ctx context.Context, orgID uuid.UUID, w OrgPageWrite) error {
	return pgx.BeginFunc(ctx, s.joined(), func(tx pgx.Tx) error { return WriteOrgPage(ctx, tx, orgID, w) })
}

// WriteOrgPage es SetOrgPage dentro de una transacción de quien llama.
func WriteOrgPage(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, w OrgPageWrite) error {
	if w.About != nil {
		if err := setOrgAbout(ctx, tx, orgID, *w.About); err != nil {
			return err
		}
	}
	if w.Contact != nil {
		if err := setOrgContact(ctx, tx, orgID, *w.Contact); err != nil {
			return err
		}
	}
	if w.MemberReadme != nil {
		if err := setMemberReadme(ctx, tx, orgID, *w.MemberReadme); err != nil {
			return err
		}
	}
	if w.Readme != nil {
		if err := store.New(tx).SetOrgProfileReadme(ctx, store.SetOrgProfileReadmeParams{ID: orgID, ProfileReadme: *w.Readme}); err != nil {
			return err
		}
	}
	if w.Pins != nil {
		return setPins(ctx, tx, OrgOwner(orgID), *w.Pins)
	}
	return nil
}

// pageDB es la base o una transacción abierta (donde Begin abre un punto de retorno).
type pageDB interface {
	store.DBTX
	Begin(context.Context) (pgx.Tx, error)
}

func setOrgAbout(ctx context.Context, db pageDB, orgID uuid.UUID, a OrgAbout) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE organizations SET description = $2, website = $3 WHERE id = $1`, orgID, a.Description, a.Website); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM org_links WHERE org_id = $1`, orgID); err != nil {
		return err
	}
	for i, l := range a.Links {
		if _, err := tx.Exec(ctx, `INSERT INTO org_links (org_id, position, label, url) VALUES ($1, $2, $3, $4)`, orgID, i, l.Label, l.URL); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// OrgPerson es una persona o un agente que la página de una organización enseña.
type OrgPerson struct {
	Handle string
	Name   string
	Kind   string     // person | agent, como users.kind
	Role   authz.Role // RoleNone: un agente a su cargo que no es miembro
}

// OrgPeople son los miembros listables y los agentes públicos de una organización, hasta max miembros. Quién ve la página lo
// decide antes quien llama (OrgShown).
func (s *Service) OrgPeople(ctx context.Context, orgID uuid.UUID, max int) ([]OrgPerson, error) {
	// Tres lecturas en una ida, tenga la organización una persona o muchas.
	var members []store.ListOrgMembersRow
	var flags map[uuid.UUID]memberFlags
	var agents []store.User
	err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { members, err = s.q.ListOrgMembers(ctx, orgID); return },
		func(ctx context.Context) (err error) { flags, err = s.memberFlags(ctx, orgID); return },
		func(ctx context.Context) (err error) { agents, err = s.q.ListAgentsOfOrg(ctx, &orgID); return },
	)
	if err != nil {
		return nil, err
	}
	var out []OrgPerson
	for _, m := range members {
		f, ok := flags[m.UserID]
		if !ok || m.DisabledAt.Valid || f.concealed || f.quarantined || len(out) >= max {
			continue
		}
		u := store.User{Kind: m.Kind, ProfileHidden: f.hidden, AgentPublic: f.agentPublic, ResponsibleOrgID: f.responsibleOrg}
		if !s.listedPerson(ctx, u) {
			continue
		}
		out = append(out, OrgPerson{Handle: m.Handle, Name: m.DisplayName, Kind: m.Kind, Role: authz.Role(m.Role)})
	}
	for _, a := range agents {
		if a.AgentPublic && !a.DisabledAt.Valid && !a.QuarantinedAt.Valid && !flags[a.ID].concealed && !slices.ContainsFunc(out, func(p OrgPerson) bool { return p.Handle == a.Handle }) {
			out = append(out, OrgPerson{Handle: a.Handle, Name: a.DisplayName, Kind: "agent"})
		}
	}
	return out, nil
}

// listedPerson es listable para una cuenta concreta: un agente de una organización privada no aparece aunque tenga el perfil
// activado, y una persona que ocultó su perfil tampoco.
func (s *Service) listedPerson(ctx context.Context, u store.User) bool {
	if u.Kind == "agent" {
		return s.AgentListed(ctx, u.AgentPublic, u.ResponsibleOrgID)
	}
	return !u.ProfileHidden
}

// OrgVerifiedDomain es el dominio verificado de la organización que cubre su sitio; vacío si ninguno. Solo se enseña lo que
// la organización ya publica: un dominio verificado para el SSO que no es el de su sitio no sale.
func (s *Service) OrgVerifiedDomain(ctx context.Context, orgID uuid.UUID, website string) (string, error) {
	if website == "" {
		return "", nil
	}
	domains, err := s.q.ListVerifiedOrgDomains(ctx, orgID)
	if err != nil {
		return "", err
	}
	return CoveringDomain(website, domains), nil
}

// CoveringDomain devuelve el dominio de la lista que es el del sitio, o del que el sitio es subdominio.
func CoveringDomain(website string, domains []string) string {
	u, err := url.Parse(website)
	if err != nil {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	for _, d := range domains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return d
		}
	}
	return ""
}

// OrgReleases son las últimas versiones publicadas, sin las preliminares, de los proyectos dados. Quien llama pasa solo los
// que quien mira puede ver.
func (s *Service) OrgReleases(ctx context.Context, projects []uuid.UUID, limit int) ([]FeedRelease, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `
		SELECT project_id, tag, title, published_at FROM releases
		WHERE state = 'published' AND NOT prerelease AND published_at IS NOT NULL AND project_id = ANY($1)
		ORDER BY published_at DESC, tag LIMIT $2`, projects, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (FeedRelease, error) {
		var v FeedRelease
		err := r.Scan(&v.ProjectID, &v.Tag, &v.Title, &v.At)
		return v, err
	})
}

// MemberReadme es el texto que la organización enseña solo a sus miembros; vacío si no hay. Quién es miembro lo decide quien
// llama (org.read).
func (s *Service) MemberReadme(ctx context.Context, orgID uuid.UUID) (string, error) {
	var text string
	err := db.Joined{Pool: s.pool}.QueryRow(ctx, `SELECT readme FROM org_member_readmes WHERE org_id = $1`, orgID).Scan(&text)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return text, err
}

// SetMemberReadme guarda el texto, ya validado con CleanProfileReadme; vacío lo quita.
func (s *Service) SetMemberReadme(ctx context.Context, orgID uuid.UUID, text string) error {
	return setMemberReadme(ctx, s.pool, orgID, text)
}

func setMemberReadme(ctx context.Context, db pageDB, orgID uuid.UUID, text string) error {
	if text == "" {
		_, err := db.Exec(ctx, `DELETE FROM org_member_readmes WHERE org_id = $1`, orgID)
		return err
	}
	_, err := db.Exec(ctx, `
		INSERT INTO org_member_readmes (org_id, readme) VALUES ($1, $2)
		ON CONFLICT (org_id) DO UPDATE SET readme = excluded.readme`, orgID, text)
	return err
}

// memberFlags es lo que de cada miembro decide si sale en la página.
type memberFlags struct {
	concealed, hidden, agentPublic, quarantined bool
	responsibleOrg                              *uuid.UUID
}

func (s *Service) memberFlags(ctx context.Context, orgID uuid.UUID) (map[uuid.UUID]memberFlags, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT m.user_id, m.concealed, u.profile_hidden, u.agent_public, u.quarantined_at IS NOT NULL,
		u.responsible_org_id FROM org_members m JOIN users u ON u.id = m.user_id WHERE m.org_id = $1`, orgID)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]memberFlags{}
	var id uuid.UUID
	var f memberFlags
	_, err = pgx.ForEachRow(rows, []any{&id, &f.concealed, &f.hidden, &f.agentPublic, &f.quarantined, &f.responsibleOrg}, func() error {
		out[id] = f
		return nil
	})
	return out, err
}

// Listing dice si la cuenta es miembro y si sale en la página de la organización.
func (s *Service) Listing(ctx context.Context, orgID, userID uuid.UUID) (member, listed bool, err error) {
	err = db.Joined{Pool: s.pool}.QueryRow(ctx, `SELECT NOT concealed FROM org_members WHERE org_id = $1 AND user_id = $2`, orgID, userID).Scan(&listed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	return err == nil, listed, err
}

// SetListing pone o quita a la cuenta de la página de su organización; false si no es miembro. Solo cambia lo propio: quien
// llama pasa la cuenta que actúa.
func (s *Service) SetListing(ctx context.Context, orgID, userID uuid.UUID, listed bool) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE org_members SET concealed = $3 WHERE org_id = $1 AND user_id = $2`, orgID, userID, !listed)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}
