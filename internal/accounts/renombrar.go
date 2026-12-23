package accounts

// Renombrar organizaciones, cuentas y proyectos (docs/diseno/renombrar.md). Cambia solo la dirección: permisos e historia van
// por identificador. El nombre de antes queda reservado (renamed_names, o project_redirects en los proyectos) y en jig no
// cambia nada.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/hechos"
	"jighub/internal/nombres"
	"jighub/internal/rls"
	"jighub/internal/sites"
	"jighub/internal/store"
)

// RenameLimit es cuántas veces puede cambiar de nombre una misma cosa en 30 días.
const RenameLimit = 3

const renameWindow = 30 * 24 * time.Hour

const (
	renamedOrg     = "org"
	renamedUser    = "user"
	renamedProject = "project"
)

// orgRenameBlockers es por qué una organización (o un espacio personal) no puede cambiar de nombre todavía.
var orgRenameBlockers = map[string]string{
	"instalacion": "Es la organización de esta instalación: su nombre está en la configuración del servidor y no se cambia desde aquí.",
	"personal":    "Es un espacio personal: su nombre es el de la cuenta. Su persona lo cambia en Ajustes, Nombre de usuario.",
	"paquetes":    "Tiene paquetes publicados. La dirección de cada uno lleva este nombre y quien lo instala dejaría de encontrarlo.",
	"moderacion":  "La administración la tiene cerrada, o a alguno de sus proyectos: no se cambia hasta que se levante.",
	"importando":  "Hay una importación o una migración sin terminar. Espera a que acabe o cancélala.",
}

var projectRenameBlockers = map[string]string{
	"nombre":     "Ese nombre ya está ocupado en esta organización, o reservado por un proyecto que se llamó así.",
	"moderacion": "La administración tiene cerrado el proyecto o su organización: no se cambia hasta que se levante.",
	"paquetes":   "Tiene paquetes genéricos publicados. Su dirección de descarga lleva el nombre del proyecto y dejaría de existir.",
	"importando": "Hay una importación o una migración sin terminar. Espera a que acabe o cancélala.",
}

// OrgRenamePreview es lo que la pantalla enseña antes de confirmar: por qué no se puede, o qué queda apuntando al nombre de antes.
type OrgRenamePreview struct {
	Blocker string
	Effects store.CountOrgRenameEffectsRow
}

// AccountRenamePreview es lo mismo para la cuenta; Space es su espacio personal, que se renombra con ella.
type AccountRenamePreview struct {
	Blocker string
	Space   *store.Organization
	Effects store.CountOrgRenameEffectsRow
}

// ProjectRenamePreview es lo mismo para un proyecto.
type ProjectRenamePreview struct {
	Blocker string
	Effects store.CountProjectRenameEffectsRow
}

func ownSession(c Caller) error {
	if c.Actor.Token != nil || !c.Actor.IsHuman() {
		return forbidden("Un nombre lo cambia una persona con su sesión en la web, no un token ni un agente.")
	}
	return nil
}

// newAddress limpia y comprueba el nombre nuevo de una organización o una cuenta. Que no choque con otro se mira dentro de la
// transacción (nameFree).
func newAddress(c Caller, current, raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if name == current {
		return "", invalid("«%s» es el nombre que ya tiene.", name)
	}
	if err := ValidHandle(name); err != nil {
		return "", err
	}
	if !c.Actor.Admin && (skeletons[Skeleton(name)] || Impersonates(name)) {
		return "", reservedLookalike(name)
	}
	return name, nil
}

func nameInUse(name string) error {
	return &Error{Kind: KindConflict, Reason: HandleTaken, Msg: fmt.Sprintf("«%s» ya está en uso, reservado o se parece demasiado a un nombre que ya existe. Elige otro.", name)}
}

// nameFree exige que nadie más tenga, ni haya tenido, el nombre o uno que se le parezca.
func nameFree(ctx context.Context, q store.Querier, name string, user, org *uuid.UUID) error {
	taken, err := q.NameTakenForRename(ctx, store.NameTakenForRenameParams{Skeleton: Skeleton(name), UserID: user, OrgID: org})
	if err != nil {
		return err
	}
	if taken {
		return nameInUse(name)
	}
	return nil
}

// renameRate es el freno: RenameLimit cambios de la misma cosa en 30 días.
func (s *Service) renameRate(ctx context.Context, q store.Querier, kind string, subject uuid.UUID) error {
	r, err := q.CountRecentRenames(ctx, store.CountRecentRenamesParams{Kind: kind, Subject: subject})
	if err != nil || r.N < RenameLimit {
		return err
	}
	again := r.Oldest.Time.Add(renameWindow)
	return &Error{Kind: KindRate, Retry: max(again.Sub(s.now()), time.Minute),
		Msg: fmt.Sprintf("Ya se cambió %d veces en 30 días. Podrás volver a cambiarlo el %s.", RenameLimit, again.Format("02/01/2006"))}
}

// orgBlocker es el motivo, o "", de que esa organización no pueda cambiar de nombre. personal permite el espacio personal (lo
// pide la cuenta).
func (s *Service) orgBlocker(ctx context.Context, q store.Querier, org store.Organization, personal bool) (string, error) {
	if s.InstallOrg != "" && org.Slug == s.InstallOrg {
		return "instalacion", nil
	}
	if !personal {
		if _, err := q.GetPersonalSpaceOwner(ctx, org.ID); err == nil {
			return "personal", nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	return q.OrgRenameBlocker(ctx, org.ID)
}

// personalSpace es el espacio personal de la cuenta, o nil si no tiene.
func (s *Service) personalSpace(ctx context.Context, u store.User) (*store.Organization, error) {
	org, err := s.q.GetOrgBySlug(ctx, u.Handle)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	owner, err := s.q.GetPersonalSpaceOwner(ctx, org.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && owner != u.ID {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &org, nil
}

// moveOrg cambia el nombre corto y las etiquetas de los sitios web, que lo llevan.
func moveOrg(ctx context.Context, q *store.Queries, org store.Organization, name string) (store.Organization, error) {
	out, err := q.RenameOrgSlug(ctx, store.RenameOrgSlugParams{NewSlug: name, ID: org.ID})
	if err != nil {
		return out, err
	}
	all, err := q.ListOrgSiteProjects(ctx, org.ID)
	if err != nil {
		return out, err
	}
	for _, p := range all {
		if err := q.SetSiteLabel(ctx, store.SetSiteLabelParams{ProjectID: p.ProjectID, Label: sites.Label(name, p.Slug, p.ProjectID)}); err != nil {
			return out, err
		}
	}
	return out, nil
}

// ---- organizaciones ----

func (s *Service) mayRenameOrg(ctx context.Context, c Caller, org store.Organization) error {
	if err := ownSession(c); err != nil {
		return err
	}
	return s.must(ctx, c, authz.OrgSettings, authz.OrgRes(org.ID), &org.ID, "org", org.Slug)
}

// PreviewOrgRename junta lo que pasará. Solo para un dueño.
func (s *Service) PreviewOrgRename(ctx context.Context, c Caller, org store.Organization) (OrgRenamePreview, error) {
	var out OrgRenamePreview
	if err := s.mayRenameOrg(ctx, c, org); err != nil {
		return out, err
	}
	ctx = rls.WithOrg(ctx, org.ID)
	why, err := s.orgBlocker(ctx, s.q, org, false)
	if err != nil {
		return out, err
	}
	out.Blocker = orgRenameBlockers[why]
	if out.Blocker == "" {
		var rate *Error
		if err := s.renameRate(ctx, s.q, renamedOrg, org.ID); errors.As(err, &rate) {
			out.Blocker = rate.Msg
		} else if err != nil {
			return out, err
		}
	}
	out.Effects, err = s.q.CountOrgRenameEffects(ctx, org.ID)
	return out, err
}

// RenameOrg cambia el nombre corto de una organización. typed es el de ahora, escrito por la persona; la web pide además que
// confirme quién es.
func (s *Service) RenameOrg(ctx context.Context, c Caller, org store.Organization, raw, typed string) (store.Organization, error) {
	if err := s.mayRenameOrg(ctx, c, org); err != nil {
		return org, err
	}
	if strings.TrimSpace(typed) != org.Slug {
		return org, invalid("Para cambiarlo, escribe el nombre de ahora exactamente: «%s».", org.Slug)
	}
	name, err := newAddress(c, org.Slug, raw)
	if err != nil {
		return org, err
	}
	ctx = rls.WithOrg(ctx, org.ID)
	out := org
	err = s.txIn(ctx, &org.ID, func(in context.Context, q *store.Queries) error {
		if err := LockAccess(in, q, []uuid.UUID{org.ID}, nil, c.Actor.ID); err != nil {
			return err
		}
		if ok, err := Active(in, q, c.Actor.ID); err != nil {
			return err
		} else if !ok || !authz.New(q).Can(in, c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) {
			return errStale
		}
		cur, err := q.GetOrg(in, org.ID)
		if err != nil {
			return err
		}
		if cur.Slug != org.Slug {
			return conflict("La organización cambió mientras lo confirmabas. Vuelve a abrir la página.")
		}
		why, err := s.orgBlocker(in, q, cur, false)
		if err != nil {
			return err
		}
		if msg, ok := orgRenameBlockers[why]; ok {
			return conflict("%s", msg)
		}
		if err := s.renameRate(in, q, renamedOrg, cur.ID); err != nil {
			return err
		}
		if err := nameFree(in, q, name, nil, &cur.ID); err != nil {
			return err
		}
		if out, err = moveOrg(in, q, cur, name); err != nil {
			return err
		}
		if err := q.AddRenamedName(in, store.AddRenamedNameParams{Kind: renamedOrg, Slug: cur.Slug, Subject: cur.ID, RenamedBy: &c.Actor.ID}); err != nil {
			return err
		}
		return audit.Write(in, q, audit.Event{OrgID: &cur.ID, Action: audit.OrgRenamed, ResourceKind: "org", ResourceID: name, IP: c.IP,
			Detail: map[string]any{"de": cur.Slug, "a": name}}.By(c.Actor))
	})
	switch {
	case errors.Is(err, errStale):
		return org, s.denied(ctx, c, &org.ID, authz.OrgSettings, "org", org.Slug)
	case isUnique(err):
		return org, nameInUse(name)
	case err != nil:
		return org, err
	}
	return out, nil
}

// ---- cuentas ----

func (s *Service) renamingAccount(ctx context.Context, c Caller) (store.User, error) {
	if err := ownSession(c); err != nil {
		return store.User{}, err
	}
	u, err := s.q.GetUser(ctx, c.Actor.ID)
	if err != nil {
		return u, err
	}
	if u.Kind != "person" {
		return u, forbidden("El nombre de un agente es con el que firma en jig: no se cambia.")
	}
	return u, nil
}

// PreviewAccountRename junta lo que pasará al cambiar el propio nombre de usuario.
func (s *Service) PreviewAccountRename(ctx context.Context, c Caller) (AccountRenamePreview, error) {
	var out AccountRenamePreview
	u, err := s.renamingAccount(ctx, c)
	if err != nil {
		return out, err
	}
	ctx = rls.Maintenance(ctx, "cambio de nombre de usuario: su espacio personal; cada consulta filtra por sus ids")
	if out.Space, err = s.personalSpace(ctx, u); err != nil {
		return out, err
	}
	if out.Space != nil {
		why, err := s.orgBlocker(ctx, s.q, *out.Space, true)
		if err != nil {
			return out, err
		}
		if msg, ok := orgRenameBlockers[why]; ok {
			out.Blocker = "Tu espacio personal se renombra contigo y ahora no puede. " + msg
		}
		if out.Effects, err = s.q.CountOrgRenameEffects(ctx, out.Space.ID); err != nil {
			return out, err
		}
	}
	if out.Blocker == "" {
		var rate *Error
		if err := s.renameRate(ctx, s.q, renamedUser, u.ID); errors.As(err, &rate) {
			out.Blocker = rate.Msg
		} else if err != nil {
			return out, err
		}
	}
	return out, nil
}

// RenameAccount cambia el nombre de usuario de quien lo pide, con su espacio personal. typed es el de ahora.
func (s *Service) RenameAccount(ctx context.Context, c Caller, raw, typed string) (store.User, error) {
	u, err := s.renamingAccount(ctx, c)
	if err != nil {
		return u, err
	}
	if strings.TrimPrefix(strings.TrimSpace(typed), "@") != u.Handle {
		return u, invalid("Para cambiarlo, escribe tu nombre de usuario de ahora exactamente: «%s».", u.Handle)
	}
	name, err := newAddress(c, u.Handle, raw)
	if err != nil {
		return u, err
	}
	all := rls.Maintenance(ctx, "cambio de nombre de usuario: sus firmas están en varias organizaciones; cada consulta filtra por sus ids")
	space, err := s.personalSpace(all, u)
	if err != nil {
		return u, err
	}
	var orgs []uuid.UUID
	var spaceID *uuid.UUID
	if space != nil {
		orgs, spaceID = []uuid.UUID{space.ID}, &space.ID
	}
	out := u
	err = s.txIn(all, nil, func(in context.Context, q *store.Queries) error {
		if err := LockAccess(in, q, orgs, nil, u.ID); err != nil {
			return err
		}
		if ok, err := Active(in, q, u.ID); err != nil {
			return err
		} else if !ok {
			return errStale
		}
		cur, err := q.GetUser(in, u.ID)
		if err != nil {
			return err
		}
		if cur.Handle != u.Handle {
			return conflict("Tu nombre cambió mientras lo confirmabas. Vuelve a abrir la página.")
		}
		if space != nil {
			why, err := s.orgBlocker(in, q, *space, true)
			if err != nil {
				return err
			}
			if msg, ok := orgRenameBlockers[why]; ok {
				return conflict("Tu espacio personal se renombra contigo y ahora no puede. %s", msg)
			}
		}
		if err := s.renameRate(in, q, renamedUser, u.ID); err != nil {
			return err
		}
		if err := nameFree(in, q, name, &u.ID, spaceID); err != nil {
			return err
		}
		// Primero la cuenta: la base deja que el espacio tome el nombre que la cuenta ya tiene.
		if out, err = q.RenameUserHandle(in, store.RenameUserHandleParams{NewHandle: name, ID: u.ID}); err != nil {
			return err
		}
		if space != nil {
			if _, err := moveOrg(in, q, *space, name); err != nil {
				return err
			}
		}
		if err := q.RenameSignatures(in, store.RenameSignaturesParams{NewHandle: name, UserID: u.ID, OldHandle: u.Handle}); err != nil {
			return err
		}
		if err := q.AddRenamedName(in, store.AddRenamedNameParams{Kind: renamedUser, Slug: u.Handle, Subject: u.ID, RenamedBy: &u.ID}); err != nil {
			return err
		}
		detail := map[string]any{"de": u.Handle, "a": name}
		// El recurso es el identificador: por nombre, el registro de seguridad no sabría de quién es la línea del cambio.
		if err := audit.Write(in, q, audit.Event{Action: audit.AccountRenamed, ResourceKind: "user", ResourceID: u.ID.String(), IP: c.IP,
			Detail: detail}.By(c.Actor)); err != nil {
			return err
		}
		if space == nil {
			return nil
		}
		return audit.Write(in, q, audit.Event{OrgID: &space.ID, Action: audit.OrgRenamed, ResourceKind: "org", ResourceID: name, IP: c.IP, Detail: detail}.By(c.Actor))
	})
	switch {
	case errors.Is(err, errStale):
		return u, s.denied(ctx, c, nil, "account.rename", "user", u.Handle)
	case isUnique(err):
		return u, nameInUse(name)
	case err != nil:
		return u, err
	}
	return out, nil
}

// ---- proyectos ----

func (s *Service) mayRenameProject(ctx context.Context, c Caller, p store.Project) error {
	// Con sesión, o con un token de `jh` al que la persona le marcó project.rename.
	return s.must(ctx, c, authz.ProjectRename, authz.ProjectRes(p), &p.OrgID, "project", p.Slug)
}

// renameable son las negativas que se leen en la fila del proyecto.
func renameable(p store.Project) error {
	switch {
	case p.ArchivedAt.Valid:
		return conflict("Está archivado: reábrelo antes de cambiarle la dirección.")
	case p.JigdDoubtMs != nil:
		return errInDoubt
	case Replaced(p.JigdProject):
		return conflict("Este registro está desligado de jig: no se le cambia la dirección.")
	}
	return nil
}

// PreviewProjectRename junta lo que pasará. Solo para quien puede cambiarlo.
func (s *Service) PreviewProjectRename(ctx context.Context, c Caller, p store.Project) (ProjectRenamePreview, error) {
	var out ProjectRenamePreview
	if err := s.mayRenameProject(ctx, c, p); err != nil {
		return out, err
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	var refusal *Error
	if err := renameable(p); errors.As(err, &refusal) {
		out.Blocker = refusal.Msg
	} else if err != nil {
		return out, err
	}
	if out.Blocker == "" {
		why, err := s.q.ProjectRenameBlocker(ctx, store.ProjectRenameBlockerParams{OrgID: p.OrgID, NewSlug: "", ProjectID: p.ID})
		if err != nil {
			return out, err
		}
		out.Blocker = projectRenameBlockers[why]
	}
	if out.Blocker == "" {
		if err := s.renameRate(ctx, s.q, renamedProject, p.ID); errors.As(err, &refusal) {
			out.Blocker = refusal.Msg
		} else if err != nil {
			return out, err
		}
	}
	var err error
	out.Effects, err = s.q.CountProjectRenameEffects(ctx, p.ID)
	return out, err
}

// RenameProject cambia la dirección de un proyecto; en jig conserva su nombre. typed es la dirección de ahora.
func (s *Service) RenameProject(ctx context.Context, c Caller, p store.Project, raw, typed string) (store.Project, error) {
	if err := s.mayRenameProject(ctx, c, p); err != nil {
		return p, err
	}
	if strings.TrimSpace(typed) != p.Slug {
		return p, invalid("Para cambiarlo, escribe el nombre de ahora exactamente: «%s».", p.Slug)
	}
	name := strings.TrimSpace(raw)
	if name == p.Slug {
		return p, campoerr.Con(invalid("«%s» es el nombre que ya tiene.", name), campoerr.Dato{Field: "slug", Expected: "un nombre distinto del actual"})
	}
	if !nombres.ValidProject(name) {
		return p, campoerr.Con(invalid("El nombre corto del proyecto usa letras, números, punto, guion y guion bajo, y empieza por letra o número."), campoerr.Dato{Field: "slug", Expected: "letras, números, punto, guion y guion bajo, y empieza por letra o número"})
	}
	if nombres.ReservedProject(name) {
		return p, reservedLookalike(name)
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return p, err
	}
	if p.Name == p.Slug { // el nombre visible cambia con la dirección
		if err := CheckVisibleName(ctx, s.q, name, org.Slug); err != nil {
			return p, err
		}
	}
	out := p
	err = s.txIn(ctx, &p.OrgID, func(in context.Context, q *store.Queries) error {
		if err := LockAccess(in, q, []uuid.UUID{p.OrgID}, nil, c.Actor.ID); err != nil {
			return err
		}
		if ok, err := Active(in, q, c.Actor.ID); err != nil {
			return err
		} else if !ok || !authz.New(q).Can(in, c.Actor, authz.ProjectRename, authz.ProjectRes(p)) {
			return errStale
		}
		cur, err := q.LockProjectForTransfer(in, p.ID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (cur.OrgID != p.OrgID || cur.Slug != p.Slug) {
			return conflict("El proyecto cambió mientras lo confirmabas. Vuelve a abrir la página.")
		}
		if err != nil {
			return err
		}
		if err := renameable(cur); err != nil {
			return err
		}
		why, err := q.ProjectRenameBlocker(in, store.ProjectRenameBlockerParams{OrgID: cur.OrgID, NewSlug: name, ProjectID: cur.ID})
		if err != nil {
			return err
		}
		if msg, ok := projectRenameBlockers[why]; ok {
			return conflict("%s", msg)
		}
		if err := s.renameRate(in, q, renamedProject, cur.ID); err != nil {
			return err
		}
		if out, err = q.RenameProjectSlug(in, store.RenameProjectSlugParams{NewSlug: name, ID: cur.ID, OrgID: cur.OrgID}); err != nil {
			return err
		}
		if err := q.DropRenameRedirect(in, store.DropRenameRedirectParams{OrgID: cur.OrgID, Slug: name, ProjectID: &cur.ID}); err != nil {
			return err
		}
		if !nombres.SameProject(name, cur.Slug) { // si solo cambian las mayúsculas, la dirección de antes es la misma
			if err := q.AddRenameRedirect(in, store.AddRenameRedirectParams{OrgID: cur.OrgID, Slug: cur.Slug, ProjectID: &cur.ID, Actor: &c.Actor.ID}); err != nil {
				return err
			}
		}
		if _, err := q.GetProjectSite(in, cur.ID); err == nil {
			if err := q.SetSiteLabel(in, store.SetSiteLabelParams{ProjectID: cur.ID, Label: sites.Label(org.Slug, name, cur.ID)}); err != nil {
				return err
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := q.AddRenamedName(in, store.AddRenamedNameParams{Kind: renamedProject, Slug: cur.Slug, Subject: cur.ID, RenamedBy: &c.Actor.ID}); err != nil {
			return err
		}
		return audit.Write(in, q, audit.Event{OrgID: &cur.OrgID, Action: audit.ProjectRenamed, ResourceKind: "project", ResourceID: name, IP: c.IP,
			Detail: map[string]any{"de": org.Slug + "/" + cur.Slug, "a": org.Slug + "/" + name}}.By(c.Actor))
	})
	switch {
	case errors.Is(err, errStale):
		return p, s.denied(ctx, c, &p.OrgID, authz.ProjectRename, "project", p.Slug)
	case isUnique(err):
		return p, conflict("%s", projectRenameBlockers["nombre"])
	case err != nil:
		return p, err
	}
	if out.Slug != "" && out.Slug != p.Slug {
		hechos.Anotar(ctx, s.q, out, hechos.Renamed, c.Actor, map[string]any{"from": p.Slug, "to": out.Slug})
	}
	return out, nil
}

// ---- direcciones de antes ----

// FormerOrg es la organización que respondía en slug antes de cambiar de nombre. Solo con slug libre: quien llama ya no
// encontró ninguna con él. No mira permisos.
func FormerOrg(ctx context.Context, q store.Querier, slug string) (store.Organization, bool) {
	org, err := q.GetOrgByFormerSlug(ctx, strings.ToLower(slug))
	return org, err == nil && org.Slug != slug
}

// FormerUser es la cuenta que se llamó así. No mira permisos.
func FormerUser(ctx context.Context, q store.Querier, handle string) (store.User, bool) {
	u, err := q.GetUserByFormerHandle(ctx, strings.ToLower(handle))
	return u, err == nil && !u.DeletedAt.Valid && u.Handle != handle
}
