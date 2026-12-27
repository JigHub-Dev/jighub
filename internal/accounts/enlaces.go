package accounts

// Enlaces de invitación (docs/diseno/enlace-de-invitacion.md): quien puede dar acceso a una organización o a un proyecto crea
// un enlace de uno o varios usos, lo copia y lo manda por donde quiera. Abrirlo no acepta nada: se acepta a mano, con una cuenta que
// ya entró, y ahí se vuelve a comprobar todo.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/miembros"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	invitationTTL = 7 * 24 * time.Hour
	// MaxPendingLinks es cuántos enlaces sin usar puede tener a la vez una organización, los de sus proyectos incluidos.
	MaxPendingLinks = 50
	// MaxLinkUses y MaxLinkTTL son lo más que admite un enlace.
	MaxLinkUses = 100
	MaxLinkTTL  = 30 * 24 * time.Hour
)

// LinkSpec es cómo se pide un enlace. Uses 0 es uno; TTL 0, siete días.
type LinkSpec struct {
	Role        authz.Role
	Note        string
	Uses        int
	TTL         time.Duration
	AccessUntil *time.Time // solo en los de proyecto: cuándo caduca el acceso que da
}

// errLinkGone responde a todo enlace que no vale, exista o no.
var errLinkGone = errFijo(KindNotFound, textos.OrgCInvitacionNoVale)

// linkHash es lo que se guarda de un enlace. El de un proyecto se resume con otro dominio: una versión anterior de jighub, que
// no conoce project_id, no lo encuentra y no lo puede tomar por una invitación a la organización.
func linkHash(token string, project bool) []byte {
	if project {
		token = "proyecto:" + token
	}
	return secret.Hash(token)
}

// LinkHashes son los resúmenes bajo los que puede estar guardado un secreto.
func LinkHashes(token string) [][]byte {
	return [][]byte{linkHash(token, false), linkHash(token, true)}
}

// Link es un enlace de invitación que vale. Project es nil en los de organización.
type Link struct {
	Inv     store.OrgInvitation
	Org     store.Organization
	Project *store.Project
	Inviter store.User
}

// FindLink devuelve el enlace de uno de esos resúmenes si sigue valiendo para viewer (uuid.Nil: sin sesión): pendiente, no
// tomado por otra cuenta, de un proyecto sin archivar y creado por alguien que todavía puede dar ese acceso. Todo lo demás es
// el mismo «no existe».
func FindLink(ctx context.Context, q store.Querier, hashes [][]byte, viewer uuid.UUID) (Link, error) {
	var l Link
	var err error
	gone := errLinkGone
	l.Inv, err = q.FindInvitation(ctx, hashes)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, gone
	}
	if err != nil {
		return l, err
	}
	if l.Inv.CreatedBy == nil || l.Inv.ClaimedBy != nil && *l.Inv.ClaimedBy != viewer {
		return l, gone
	}
	if l.Org, err = q.GetOrg(ctx, l.Inv.OrgID); err != nil {
		return l, err
	}
	act, res := authz.OrgMembersManage, authz.OrgRes(l.Org.ID)
	if l.Inv.ProjectID != nil {
		p, err := q.GetProjectByID(ctx, *l.Inv.ProjectID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (p.OrgID != l.Org.ID || p.ArchivedAt.Valid) {
			return l, gone
		}
		if err != nil {
			return l, err
		}
		l.Project, act, res = &p, authz.ProjectAccess, authz.ProjectRes(p)
	}
	if l.Inviter, err = q.GetUser(ctx, *l.Inv.CreatedBy); err != nil {
		return l, err
	}
	// Se pregunta por otra persona: sin la sesión de quien mira.
	if l.Inviter.DisabledAt.Valid || l.Inviter.DeletedAt.Valid || !authz.New(q).Can(authz.WithoutSession(ctx), authz.ActorOf(l.Inviter), act, res) {
		return l, gone
	}
	return l, nil
}

// CreateInvitation emite un enlace para sumar a alguien a la organización. Devuelve el secreto: solo existe ahora.
func (s *Service) CreateInvitation(ctx context.Context, c Caller, org store.Organization, role authz.Role, note string) (string, store.OrgInvitation, error) {
	return s.CreateLink(ctx, c, org, nil, LinkSpec{Role: role, Note: note})
}

// CreateProjectInvitation emite un enlace que da un rol en el proyecto, sin sumar a la organización.
func (s *Service) CreateProjectInvitation(ctx context.Context, c Caller, p store.Project, role authz.Role, note string) (string, store.OrgInvitation, error) {
	return s.CreateProjectInvitationUntil(ctx, c, p, role, note, nil)
}

// CreateProjectInvitationUntil es CreateProjectInvitation con la fecha en que caducará el acceso que da (nil: sin fecha).
func (s *Service) CreateProjectInvitationUntil(ctx context.Context, c Caller, p store.Project, role authz.Role, note string, until *time.Time) (string, store.OrgInvitation, error) {
	return s.CreateLink(ctx, c, store.Organization{ID: p.OrgID}, &p, LinkSpec{Role: role, Note: note, AccessUntil: until})
}

// linkPerm es con qué se gestionan los enlaces de una organización (p nil) o de un proyecto. Quien llega con un token (jh, la
// API, MCP) necesita el permiso que la persona marcó para eso.
func linkPerm(c Caller, org store.Organization, p *store.Project) (act authz.Action, res authz.Resource, kind, name string) {
	token := c.Actor.Token != nil
	if p != nil {
		act = authz.ProjectAccess
		if token {
			act = authz.ProjectInvites
		}
		return act, authz.ProjectRes(*p), "project", p.Slug
	}
	act = authz.OrgMembersManage
	if token {
		act = authz.OrgInvites
	}
	return act, authz.OrgRes(org.ID), "org", org.Slug
}

// CreateLink emite un enlace a la organización (p nil) o a un proyecto suyo. Devuelve el secreto: solo existe ahora.
func (s *Service) CreateLink(ctx context.Context, c Caller, o store.Organization, p *store.Project, spec LinkSpec) (string, store.OrgInvitation, error) {
	return s.createLink(ctx, c, o, p, spec, nil)
}

// RenewLink cambia un enlace sin usar, caducado o no, por otro igual: mismo rol, nota, plazo y fecha de acceso, con los usos que
// le quedaban. El anterior deja de valer. Pide, comprueba y gasta lo mismo que crear uno.
func (s *Service) RenewLink(ctx context.Context, c Caller, o store.Organization, p *store.Project, id uuid.UUID) (string, store.OrgInvitation, error) {
	act, res, kind, name := linkPerm(c, o, p)
	if err := s.must(ctx, c, act, res, &o.ID, kind, name); err != nil {
		return "", store.OrgInvitation{}, err
	}
	in := store.GetOpenLinkParams{ID: id, OrgID: o.ID}
	if p != nil {
		in.ProjectID = &p.ID
	}
	old, err := s.q.GetOpenLink(ctx, in)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", store.OrgInvitation{}, errFijo(KindNotFound, textos.OrgCInvitacionNoPendiente)
	}
	if err != nil {
		return "", store.OrgInvitation{}, err
	}
	// Las dos fechas las ponen relojes distintos: se redondea a la hora y no sale de los límites de un enlace.
	ttl := min(max(old.ExpiresAt.Time.Sub(old.CreatedAt.Time).Round(time.Hour), time.Hour), MaxLinkTTL)
	spec := LinkSpec{Role: authz.Role(old.Role), Note: old.Note, Uses: int(old.MaxUses - old.Uses), TTL: ttl}
	if old.AccessExpiresAt.Valid {
		spec.AccessUntil = &old.AccessExpiresAt.Time
	}
	return s.createLink(ctx, c, o, p, spec, &old)
}

// createLink es CreateLink; con old, además anula ese en la misma transacción.
func (s *Service) createLink(ctx context.Context, c Caller, o store.Organization, p *store.Project, spec LinkSpec, old *store.OrgInvitation) (string, store.OrgInvitation, error) {
	org, role, note, until := o.ID, spec.Role, spec.Note, spec.AccessUntil
	act, res, kind, name := linkPerm(c, o, p)
	uses, ttl := spec.Uses, spec.TTL
	if uses == 0 {
		uses = 1
	}
	if ttl == 0 {
		ttl = invitationTTL
	}
	var inv store.OrgInvitation
	if err := s.must(ctx, c, act, res, &org, kind, name); err != nil {
		return "", inv, err
	}
	if !c.Actor.IsHuman() { // quien abra el enlace entra: eso es dar acceso
		return "", inv, errFijo(KindForbidden, textos.OrgCAgenteNoCreaEnlaces)
	}
	if !role.Valid() || role == authz.RoleOwner {
		return "", inv, atField(errFijo(KindInvalid, textos.OrgCInvitacionRoles), badLinkRole)
	}
	if uses < 1 || uses > MaxLinkUses {
		return "", inv, atField(errCon1(KindInvalid, textos.OrgCEnlaceUsos, MaxLinkUses), badLinkUses)
	}
	if ttl < time.Hour || ttl > MaxLinkTTL {
		return "", inv, atField(errFijo(KindInvalid, textos.OrgCEnlaceDura), badLinkHours)
	}
	if err := s.checkAccessDate(until, role); err != nil {
		return "", inv, err
	}
	by := c.Actor.ID
	if p != nil { // el enlace de un proyecto sirve a cualquiera: es invitar a gente de fuera (privilegios.go)
		if only, err := onlyOwnersInvite(rls.WithOrg(ctx, org), s.q, c.Actor, org); err != nil {
			return "", inv, err
		} else if only {
			return "", inv, errFijo(KindForbidden, textos.OrgCEnlacesSoloDuenos)
		}
	}
	token := secret.New("jh_inv_", 32)
	err := s.locked(ctx, org, s.allowed(c, act, res, org, kind, name), nil, func(ctx context.Context, q *store.Queries) (err error) {
		if old != nil { // primero: deja su sitio al nuevo en los topes; si algo falla después, sigue valiendo
			n, err := q.ReplaceInvitation(ctx, store.ReplaceInvitationParams{ID: old.ID, OrgID: org, ProjectID: old.ProjectID, Uses: old.Uses})
			if err != nil {
				return err
			}
			if n == 0 {
				return errFijo(KindNotFound, textos.OrgCInvitacionNoPendiente)
			}
			if err := audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.InvitationRevoked, ResourceKind: "invitation", ResourceID: old.ID.String(), IP: c.IP}.By(c.Actor)); err != nil {
				return err
			}
		}
		if p == nil { // la pendiente reserva plaza en la organización; la de un proyecto no suma miembros
			if err = s.Quota.Check(ctx, q, org, quota.Members, 1); err != nil {
				return AsQuotaError(err)
			}
		}
		if p != nil { // se vuelve a leer: pudo archivarse después de cargar la página
			if cur, err := q.GetProjectByID(ctx, p.ID); err != nil {
				return err
			} else if cur.ArchivedAt.Valid {
				return errFijo(KindConflict, textos.OrgCArchivadoAntesInvitar)
			}
		}
		if err := s.spendLink(ctx, q, c.Actor.Admin, by, org); err != nil {
			return err
		}
		in := store.CreateInvitationParams{OrgID: org, Role: string(role), Note: strings.TrimSpace(note), TokenHash: linkHash(token, p != nil),
			CreatedBy: &by, ExpiresAt: ts(s.now().Add(ttl)), AccessExpiresAt: accessDate(until), MaxUses: int32(uses)}
		// Solo el de un uso, creado a mano, puede crear una cuenta: los demás exigen tenerla ya.
		// Al cambiar uno, el nuevo no puede más que el que sustituye.
		if uses == 1 && c.Actor.Token == nil && (old == nil || old.CreaCuentas) {
			if in.CreaCuentas, err = ByAdmin(ctx, q, &by); err != nil {
				return err
			}
		}
		detail := map[string]any{"rol": role, "enlace": true, "usos": uses, "vence": in.ExpiresAt.Time.UTC().Format(time.RFC3339)}
		if p != nil {
			in.ProjectID, detail["proyecto"] = &p.ID, p.Slug
			withDate(detail, until)
		}
		if inv, err = q.CreateInvitation(ctx, in); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.InvitationCreated, ResourceKind: "invitation", ResourceID: inv.ID.String(), IP: c.IP,
			Detail: detail}.By(c.Actor))
	})
	QuotaRejected(ctx, s.q, err, audit.Event{IP: c.IP}.By(c.Actor))
	if err != nil {
		return "", inv, err
	}
	return token, inv, nil
}

// spendLink aplica los topes de un enlace nuevo: los pendientes de la organización, con su cerrojo ya tomado, y el cupo diario
// de quien invita, compartido con las invitaciones por nombre.
func (s *Service) spendLink(ctx context.Context, q *store.Queries, admin bool, by, org uuid.UUID) error {
	pending, err := q.ListPendingLinkExpiries(ctx, org)
	if err != nil {
		return err
	}
	if len(pending) >= MaxPendingLinks {
		free := pending[len(pending)-MaxPendingLinks].Time
		e := errVisto(KindRate, func(ctx context.Context) string {
			day := free.UTC().Format("02/01")
			if idioma.Actual(ctx) != idioma.ES {
				day = free.UTC().Format("Jan 2")
			}
			return textos.OrgCEnlacesPendientes.T(ctx, MaxPendingLinks, day, free.UTC().Format("15:04"))
		})
		e.Retry = max(free.Sub(s.now()), time.Minute)
		return e
	}
	if admin {
		return nil
	}
	return s.spendInvite(ctx, q, by)
}

// RevokeInvitation anula un enlace pendiente a la organización.
func (s *Service) RevokeInvitation(ctx context.Context, c Caller, org store.Organization, id uuid.UUID) error {
	act, res, kind, name := linkPerm(c, org, nil)
	if err := s.must(ctx, c, act, res, &org.ID, kind, name); err != nil {
		return err
	}
	return s.revokeLink(ctx, c, org.ID, nil, id, s.allowed(c, act, res, org.ID, kind, name))
}

// RevokeProjectLink anula un enlace pendiente a un proyecto.
func (s *Service) RevokeProjectLink(ctx context.Context, c Caller, p store.Project, id uuid.UUID) error {
	act, res, kind, name := linkPerm(c, store.Organization{ID: p.OrgID}, &p)
	if err := s.must(ctx, c, act, res, &p.OrgID, kind, name); err != nil {
		return err
	}
	return s.revokeLink(ctx, c, p.OrgID, &p.ID, id, s.allowed(c, act, res, p.OrgID, kind, name))
}

// Links son los enlaces de la organización (p nil) o de un proyecto, con quién entró por cada uno.
func (s *Service) Links(ctx context.Context, c Caller, org store.Organization, p *store.Project) ([]store.ListLinksWithUsesRow, error) {
	act, res, kind, name := linkPerm(c, org, p)
	if err := s.must(ctx, c, act, res, &org.ID, kind, name); err != nil {
		return nil, err
	}
	in := store.ListLinksWithUsesParams{OrgID: org.ID}
	if p != nil {
		in.ProjectID = &p.ID
	}
	return s.q.ListLinksWithUses(ctx, in)
}

// revokeLink solo toca los del ámbito que se autorizó: project nulo son los de la organización.
func (s *Service) revokeLink(ctx context.Context, c Caller, org uuid.UUID, project *uuid.UUID, id uuid.UUID, can permit) error {
	return s.locked(ctx, org, can, nil, func(ctx context.Context, q *store.Queries) error {
		n, err := q.RevokeInvitation(ctx, store.RevokeInvitationParams{ID: id, OrgID: org, ProjectID: project})
		if err != nil {
			return err
		}
		if n == 0 {
			return errFijo(KindNotFound, textos.OrgCInvitacionNoPendiente)
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.InvitationRevoked, ResourceKind: "invitation", ResourceID: id.String(), IP: c.IP}.By(c.Actor))
	})
}

// annulUnclaimed anula los enlaces sin tomar de la organización cuando se expulsa de ella a u. Un agente no acepta enlaces.
func annulUnclaimed(ctx context.Context, q *store.Queries, org uuid.UUID, u store.User) (int64, error) {
	if u.Kind != "person" {
		return 0, nil
	}
	return q.RevokeUnclaimedLinks(ctx, org)
}

// annulProjectLinks anula los enlaces sin tomar de p si a u, persona de fuera de la organización, ya no le queda el acceso
// directo que tenía. A un miembro no: sigue siendo de la casa, y el que hubiera tomado lo anula la base.
func annulProjectLinks(ctx context.Context, q *store.Queries, p store.Project, u store.User) (int64, error) {
	if u.Kind != "person" {
		return 0, nil
	}
	if _, err := q.DirectProjectRole(ctx, store.DirectProjectRoleParams{Project: p.ID, Member: u.ID}); !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: p.OrgID, UserID: u.ID}); !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	return q.RevokeUnclaimedProjectLinks(ctx, store.RevokeUnclaimedProjectLinksParams{OrgID: p.OrgID, Project: p.ID})
}

// LookupInvitation es FindLink para un secreto, fuera de toda transacción.
func (s *Service) LookupInvitation(ctx context.Context, token string, viewer uuid.UUID) (Link, error) {
	return FindLink(ctx, s.q, LinkHashes(token), viewer)
}

// AcceptInvitation da a quien lo pide (una persona que ya entró) lo que ofrece el enlace. Todo se vuelve a comprobar con el
// cerrojo de acceso tomado.
func (s *Service) AcceptInvitation(ctx context.Context, c Caller, token string) (Link, error) {
	if !c.Actor.IsHuman() || c.Actor.Token != nil {
		return Link{}, s.denied(ctx, c, nil, "org.invitation.accept", "invitation", "")
	}
	first, err := s.LookupInvitation(ctx, token, c.Actor.ID)
	if err != nil {
		return Link{}, err
	}
	var l Link
	var runners []uuid.UUID
	err = s.txIn(ctx, &first.Org.ID, func(ctx context.Context, q *store.Queries) (err error) {
		if err := LockAccess(ctx, q, []uuid.UUID{first.Org.ID}, nil, c.Actor.ID, first.Inviter.ID); err != nil {
			return err
		}
		if l, err = FindLink(ctx, q, [][]byte{first.Inv.TokenHash}, c.Actor.ID); err != nil {
			return err
		}
		u, err := q.GetUser(ctx, c.Actor.ID)
		if err != nil {
			return err
		}
		if u.DisabledAt.Valid || u.DeletedAt.Valid {
			return errFijo(KindInvalid, textos.OrgCCuentaDesactivada)
		}
		if cur, ok, err := linkHeld(ctx, q, l, u.ID); err != nil {
			return err
		} else if ok && l.Project == nil {
			name := l.Org.Name
			return errVisto(KindConflict, func(ctx context.Context) string { return textos.OrgCYaEresDe.T(ctx, name, cur.LabelIn(ctx)) })
		} else if ok && cur.AtLeast(authz.Role(l.Inv.Role)) {
			name := l.Project.Name
			return errVisto(KindConflict, func(ctx context.Context) string { return textos.OrgCYaTienesElRol.T(ctx, cur.LabelIn(ctx), name) })
		}
		if err := s.meetsPolicy(ctx, q, l.Org, u); err != nil {
			return err
		}
		runners, err = consumeLink(ctx, q, s.gate(), l, u, c.IP, s.now())
		return err
	})
	QuotaRejected(ctx, s.q, err, audit.Event{IP: c.IP}.By(c.Actor))
	if err == nil {
		s.NotifyRevokedRunners(ctx, runners, accessExpiredReason)
	}
	return l, err
}

// gate es la puerta de cuotas como JoinGate; nil si no hay cuotas.
func (s *Service) gate() JoinGate {
	if s.Quota == nil {
		return nil
	}
	return s.Quota
}

// linkHeld es el rol que la cuenta ya tiene en lo que ofrece el enlace: el de la organización, o el suyo directo en el proyecto.
func linkHeld(ctx context.Context, q *store.Queries, l Link, user uuid.UUID) (authz.Role, bool, error) {
	var role string
	var err error
	if l.Project == nil {
		role, err = q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: l.Org.ID, UserID: user})
	} else {
		role, err = q.DirectProjectRole(ctx, store.DirectProjectRoleParams{Project: l.Project.ID, Member: user})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return authz.RoleNone, false, nil
	}
	return authz.Role(role), err == nil, err
}

// meetsPolicy es lo que la organización exige a quien entra en ella. Quien acepta puede no ser todavía miembro, así que las
// comprobaciones de authz, que miran a los miembros, no le alcanzan.
func (s *Service) meetsPolicy(ctx context.Context, q *store.Queries, org store.Organization, u store.User) error {
	if org.RequireStrongAuth {
		if ok, err := q.HasStrongAuth(ctx, u.ID); err != nil {
			return err
		} else if !ok {
			return errFijo(KindForbidden, textos.OrgCExigeDosPasos)
		}
	}
	if !org.RequireSso {
		return nil
	}
	if s.EnterpriseAdminOnly { // en la nube la política solo vale con una conexión que puso la administración
		if on, err := q.OrgHasAdminSSO(ctx, org.ID); err != nil || !on {
			return err
		}
	}
	if ok, err := authz.New(q).HasSSOSession(ctx, authz.ActorOf(u), org.ID); err != nil {
		return err
	} else if !ok {
		return errFijo(KindForbidden, textos.OrgCExigeSSO)
	}
	return nil
}

// linkJoinable comprueba, con el cerrojo de la organización, lo que impide que una cuenta reciba lo del enlace: la baja del
// directorio y, si va a sumar un miembro, la plaza.
func linkJoinable(ctx context.Context, q *store.Queries, gate JoinGate, l Link, user store.User) error {
	// El cerrojo de la organización, el mismo que toma la baja SCIM: o la baja ya está y se ve, o esta entrada ya está y la baja
	// la quita.
	if _, err := q.LockOrgForQuota(ctx, l.Org.ID); err != nil {
		return err
	}
	// El bloqueo de la organización manda: el rol de un enlace no lo anula.
	if _, err := q.GetOrgBlockOf(ctx, store.GetOrgBlockOfParams{OrgID: l.Org.ID, Roots: []uuid.UUID{user.ID}}); err == nil {
		return errFijo(KindForbidden, textos.OrgCOrgBloqueoCuenta)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	// La baja por SCIM manda: un enlace que quedó sin usar no devuelve a quien el proveedor quitó.
	if off, err := q.ScimDeactivatedForJoin(ctx, store.ScimDeactivatedForJoinParams{OrgID: l.Org.ID, UserID: user.ID}); err != nil {
		return err
	} else if off {
		return errFijo(KindForbidden, textos.OrgCProveedorDioDeBaja)
	}
	if gate != nil && l.Project == nil {
		if err := gate.CheckJoin(ctx, q, l.Org.ID); err != nil {
			return AsQuotaError(err)
		}
	}
	return nil
}

// ClaimInvitation deja el enlace para la cuenta que se acaba de crear con él, dentro de la transacción q del alta. No le da
// nada todavía: eso lo acepta ella. gate puede ser nil.
func ClaimInvitation(ctx context.Context, q *store.Queries, gate JoinGate, l Link, user store.User, ip string) error {
	if err := linkJoinable(ctx, q, gate, l, user); err != nil {
		return err
	}
	if l.Inv.MaxUses > 1 { // no se lo queda nadie: la cuenta nueva lo acepta como las demás
		return nil
	}
	n, err := q.ClaimInvitation(ctx, store.ClaimInvitationParams{ID: l.Inv.ID, UserID: user.ID})
	if err != nil {
		return err
	}
	if n == 0 {
		return errLinkGone
	}
	return audit.Write(ctx, q, audit.Event{OrgID: &l.Org.ID, ActorID: user.ID, ActorKind: user.Kind, Action: audit.InvitationClaimed,
		ResourceKind: "invitation", ResourceID: l.Inv.ID.String(), IP: ip, Detail: map[string]any{"rol": l.Inv.Role}})
}

// consumeLink gasta el enlace y da lo que ofrece. Si algo no deja, no cambia nada. Devuelve los runners que se revocaron al
// retirar un acceso vencido que la cuenta todavía tuviera guardado.
func consumeLink(ctx context.Context, q *store.Queries, gate JoinGate, l Link, user store.User, ip string, now time.Time) (runners []uuid.UUID, err error) {
	if err := linkJoinable(ctx, q, gate, l, user); err != nil {
		return nil, err
	}
	if l.Project != nil { // un enlace de antes de la política, o de quien dejó de ser dueño, no mete a nadie de fuera
		if blocked, err := outsideBlockedBy(ctx, q, l.Inv.CreatedBy, l.Org.ID, user); err != nil {
			return nil, err
		} else if blocked {
			return nil, errOutsideOwnersOnly
		}
	}
	if first, err := q.AddInvitationUse(ctx, store.AddInvitationUseParams{InvitationID: l.Inv.ID, UserID: user.ID, OrgID: l.Org.ID}); err != nil {
		return nil, err
	} else if first == 0 {
		return nil, errFijo(KindConflict, textos.OrgCYaEntraste)
	}
	n, err := q.UseInvitation(ctx, store.UseInvitationParams{ID: l.Inv.ID, UsedBy: user.ID})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errLinkGone
	}
	detail := map[string]any{"rol": l.Inv.Role}
	if l.Project == nil {
		err = miembros.Poner(ctx, q, store.UpsertOrgMemberParams{OrgID: l.Org.ID, UserID: user.ID, Role: l.Inv.Role})
	} else {
		detail["proyecto"] = l.Project.Slug
		// Después de gastar el enlace: el corte anula los que la cuenta tenga sin usar.
		if runners, err = retireExpired(ctx, q, *l.Project, user); err != nil {
			return nil, err
		}
		offered := grant{role: authz.Role(l.Inv.Role), until: l.Inv.AccessExpiresAt.Time}
		var setBy *uuid.UUID
		if l.Inv.AccessExpiresAt.Valid {
			setBy = l.Inv.CreatedBy
			withDate(detail, &offered.until)
		}
		err = giveRole(ctx, q, now, *l.Project, user.ID, l.Inv.CreatedBy, setBy, accepted(offered))
	}
	if err != nil {
		return nil, err
	}
	return runners, audit.Write(ctx, q, audit.Event{OrgID: &l.Org.ID, ActorID: user.ID, ActorKind: user.Kind, Action: audit.InvitationUsed,
		ResourceKind: "invitation", ResourceID: l.Inv.ID.String(), IP: ip, Detail: detail})
}
