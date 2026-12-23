package community

// Qué ve quien pide (docs/COMUNIDAD-WEB.md, «Lo que no se ve»). Una sola regla para la web y la API: lo que no se puede ver
// responde igual que lo que no existe. Perfiles, seguir, observar, destacar y bloquear resuelven su objetivo aquí.

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// openProject es que el proyecto (alias p) no esté cerrado a todos (authz.Resource.Closed). publicProject es lo que cumple para
// enseñarse a cualquiera: público y sin apartar (authz.Hidden). La cuarentena no toca la visibilidad: filtrar solo por
// «public» lo enseña. listedProject además pidió aparecer en Explorar. publicFork es publicProject con el alias f.
const (
	openProject   = `p.quarantined_at IS NULL AND p.restore_closed_at IS NULL`
	publicProject = `p.visibility = 'public' AND p.jigd_doubt_ms IS NULL AND ` + openProject
	listedProject = publicProject + ` AND p.listed`
	publicFork    = `f.visibility = 'public' AND f.jigd_doubt_ms IS NULL AND f.quarantined_at IS NULL AND f.restore_closed_at IS NULL`
)

// ErrNotSeen es la respuesta común a «no existe» y «no lo puedes ver»: quien llama contesta lo mismo en los dos casos.
var ErrNotSeen = errors.New("no existe o no tienes acceso")

// Tie es el vínculo propio que quien pide viene a retirar. Con TieNone (leer o poner) hace falta ver el objetivo.
type Tie int

// Los vínculos que se pueden retirar aunque el objetivo ya no se vea.
const (
	TieNone Tie = iota
	TieFollow
	TieBlock
	TieStar
	TieWatch
)

// bounded dice si la credencial está acotada respecto de org (token limitado a proyectos u organizaciones, o vetado en ella).
// Una credencial acotada no sale de su alcance: ni retira lo que la cuenta puso fuera ni hereda el pase de la administración.
func bounded(a authz.Actor, org uuid.UUID) bool {
	return a.Token.Limited(org)
}

func (s *Service) authorizer() *authz.Authorizer { return authz.New(s.q) }

// readsInOrg dice si la credencial puede leer algún proyecto de la organización.
func (s *Service) readsInOrg(ctx context.Context, actor authz.Actor, orgID uuid.UUID) (bool, error) {
	visible, err := s.authorizer().VisibleProjects(ctx, actor)
	if err != nil {
		return false, err
	}
	for _, p := range visible {
		if p.OrgID == orgID {
			return true, nil
		}
	}
	return false, nil
}

// CanSeeProfile decide quién ve un perfil: el de una persona es público salvo que lo oculte; el de un agente, solo si su
// responsable lo activó (o quien mira es su responsable, un miembro de su organización o quien administra). actor es
// authz.Anonymous() sin cuenta. Con un token, ser miembro cuenta solo si el token llega a esa organización.
func (s *Service) CanSeeProfile(ctx context.Context, actor authz.Actor, who store.User) bool {
	// Una cuenta dada de baja que volvió con un respaldo no existe para nadie, tampoco para quien administra.
	if who.QuarantinedAt.Valid {
		return false
	}
	if !actor.IsAnonymous() && (actor.ID == who.ID || actor.Admin && !bounded(actor, uuid.Nil)) {
		return true
	}
	if who.DisabledAt.Valid {
		return false
	}
	if who.Kind != "agent" {
		return !who.ProfileHidden
	}
	if s.AgentListed(ctx, who.AgentPublic, who.ResponsibleOrgID) {
		return true
	}
	if actor.IsAnonymous() {
		return false
	}
	if who.ResponsibleUserID != nil && *who.ResponsibleUserID == actor.ID {
		return true
	}
	if who.ResponsibleOrgID == nil {
		return false
	}
	org := *who.ResponsibleOrgID
	if _, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: actor.ID}); err != nil {
		return false
	}
	if actor.Token == nil || s.authorizer().Can(ctx, actor, authz.OrgRead, authz.OrgRes(org)) {
		return true
	}
	reads, err := s.readsInOrg(ctx, actor, org)
	return err == nil && reads
}

// OrgShown dice si existe para quien pide el perfil de la organización: es pública, o quien pide es de ella (con un token, si el
// token puede verla), la administra, o lee algún proyecto suyo.
func (s *Service) OrgShown(ctx context.Context, actor authz.Actor, orgID uuid.UUID) (bool, error) {
	org, err := s.q.GetOrg(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil || !org.Private {
		return err == nil, err
	}
	if actor.IsAnonymous() {
		return false, nil
	}
	if actor.Token == nil {
		role, err := s.authorizer().OrgRole(ctx, actor, orgID)
		if err != nil || role != authz.RoleNone {
			return err == nil, err
		}
	} else if s.authorizer().Can(ctx, actor, authz.OrgRead, authz.OrgRes(orgID)) {
		return true, nil
	}
	return s.readsInOrg(ctx, actor, orgID)
}

// AccountTarget es la cuenta `handle` si actor ve su perfil (seen) o, sin verlo, si viene a retirar su propio vínculo tie.
// En cualquier otro caso, ErrNotSeen.
func (s *Service) AccountTarget(ctx context.Context, actor authz.Actor, handle string, tie Tie) (who store.User, seen bool, err error) {
	who, err = s.q.GetUserByHandle(ctx, strings.ToLower(handle))
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, false, ErrNotSeen
	}
	if err != nil {
		return store.User{}, false, err
	}
	if s.CanSeeProfile(ctx, actor, who) {
		return who, true, nil
	}
	own := false
	if !actor.IsAnonymous() && !bounded(actor, uuid.Nil) {
		switch tie {
		case TieFollow:
			own, err = s.q.IsFollowingUser(ctx, store.IsFollowingUserParams{FollowerID: actor.ID, FolloweeUserID: &who.ID})
		case TieBlock: // los bloqueos son de personas: la raíz de un agente no bloquea por esta vía
			blocked, lerr := s.q.ListUserBlocks(ctx, actor.ID)
			err = lerr
			for _, b := range blocked {
				own = own || b.ID == Root(who)
			}
		}
	}
	if err != nil {
		return store.User{}, false, err
	}
	if !own {
		return store.User{}, false, ErrNotSeen
	}
	return who, false, nil
}

// OrgTarget es AccountTarget para organizaciones (su único vínculo es seguirla).
func (s *Service) OrgTarget(ctx context.Context, actor authz.Actor, slug string, tie Tie) (org store.Organization, seen bool, err error) {
	org, err = s.q.GetOrgBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Organization{}, false, ErrNotSeen
	}
	if err != nil {
		return store.Organization{}, false, err
	}
	if seen, err = s.OrgShown(ctx, actor, org.ID); err != nil {
		return store.Organization{}, false, err
	}
	if seen {
		return org, true, nil
	}
	own := false
	if tie == TieFollow && !actor.IsAnonymous() && !bounded(actor, org.ID) {
		if own, err = s.q.IsFollowingOrg(ctx, store.IsFollowingOrgParams{FollowerID: actor.ID, FolloweeOrgID: &org.ID}); err != nil {
			return store.Organization{}, false, err
		}
	}
	if !own {
		return store.Organization{}, false, ErrNotSeen
	}
	return org, false, nil
}

// ProjectTarget es AccountTarget para proyectos: seen es poder leerlo; sin eso solo se retira la estrella o la observación.
func (s *Service) ProjectTarget(ctx context.Context, actor authz.Actor, orgSlug, slug string, tie Tie) (org store.Organization, p store.Project, seen bool, err error) {
	org, err = s.q.GetOrgBySlug(ctx, orgSlug)
	if err == nil {
		p, err = s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Organization{}, store.Project{}, false, ErrNotSeen
	}
	if err != nil {
		return store.Organization{}, store.Project{}, false, err
	}
	if s.authorizer().Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return org, p, true, nil
	}
	own := false
	if !actor.IsAnonymous() && !bounded(actor, org.ID) {
		switch tie {
		case TieStar:
			own, err = s.q.IsStarred(ctx, store.IsStarredParams{UserID: actor.ID, ProjectID: p.ID})
		case TieWatch:
			var level string
			level, err = s.WatchLevel(ctx, actor.ID, p.ID)
			own = level != WatchOff
		}
	}
	if err != nil {
		return store.Organization{}, store.Project{}, false, err
	}
	if !own {
		return store.Organization{}, store.Project{}, false, ErrNotSeen
	}
	return org, p, false, nil
}

// ---------- agentes de una organización privada ----------
//
// Decisión del usuario (docs/DECISIONES.md, 2026-12-21): un agente cuyo responsable es una organización privada solo actúa dentro
// de ella y no tiene perfil público. AgentReach es la única comprobación; la llaman las puertas de escritura (GateAs y
// CheckOrgBlock, `need` de la API, seguir, derivar, los alcances de jig y el cierre de issues desde un land).

// CodeAgentPrivateOrg es el código estable del 403 con el que la API rechaza a ese agente fuera de su organización.
const CodeAgentPrivateOrg = "agent_private_org"

// ErrAgentPrivateOrg es el rechazo. Explica cómo participar fuera sin nombrar la organización.
var ErrAgentPrivateOrg = gateErr(CodeAgentPrivateOrg, "Este agente responde por una organización privada: solo actúa dentro de ella. Para participar fuera hace falta otro agente con un responsable público (una persona o una organización pública); quien administra este puede crearlo con «Crear un agente público».")

// OrgPublic dice si la organización es pública (su ajuste, y nada más).
func (s *Service) OrgPublic(ctx context.Context, orgID uuid.UUID) (bool, error) {
	// Se pregunta por la organización que responde por un agente, que puede no ser la de la petición; solo sale un sí o un no.
	ctx = rls.Maintenance(ctx, "comunidad: si la organización que responde por un agente es pública")
	org, err := s.q.GetOrg(ctx, orgID)
	return err == nil && !org.Private, err
}

// AgentListed dice si un agente puede aparecer ante cualquiera: su responsable activó el perfil y, si es una organización, es
// pública. Ante un fallo, no aparece.
func (s *Service) AgentListed(ctx context.Context, agentPublic bool, responsibleOrg *uuid.UUID) bool {
	if !agentPublic || responsibleOrg == nil {
		return agentPublic
	}
	public, err := s.OrgPublic(ctx, *responsibleOrg)
	return err == nil && public
}

// AgentReach dice si la cuenta puede actuar en la organización target (uuid.Nil: fuera de cualquiera). Solo frena a un agente cuyo
// responsable es una organización privada, fuera de ella.
func (s *Service) AgentReach(ctx context.Context, u store.User, target uuid.UUID) error {
	if u.Kind != "agent" || u.ResponsibleOrgID == nil || *u.ResponsibleOrgID == target {
		return nil
	}
	public, err := s.OrgPublic(ctx, *u.ResponsibleOrgID)
	if err != nil || public {
		return err
	}
	return ErrAgentPrivateOrg
}
