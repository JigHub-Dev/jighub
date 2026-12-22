package web

// Las invitaciones por nombre (la nube): la persona las ve en Organizaciones y acepta o rechaza; quien invitó las retira en la
// página de miembros o en el acceso del proyecto. La regla está en internal/accounts/invitaciones_nombre.go.

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("POST /orgs/{org}/responder-invitacion", s.acct(s.orgAnswerInvite))
		g.HandleFunc("POST /orgs/{org}/invitados/{id}/retirar", s.acct(s.orgInviteWithdraw))
		p.HandleFunc("POST /{org}/{proj}/ajustes/acceso/invitacion/{id}/retirar", s.project(s.projInviteWithdraw))
	})
}

// NamedInvite es una invitación pendiente, para quien la contesta o para quien la mandó.
type NamedInvite struct {
	ID      uuid.UUID
	Handle  string // a quién
	Agent   bool
	Role    authz.Role
	Expires time.Time
	// AccessUntil es el día en que caducará el acceso al proyecto, ya escrito; vacío si no caduca.
	AccessUntil string
	// Solo para quien la contesta.
	OrgSlug, OrgName, Project, By string
}

// invitesAccepted dice si aquí entrar en algo ajeno se acepta (la nube): cambia lo que dicen los formularios.
func (s *Server) invitesAccepted() bool { return s.cfg.Mode == config.ModeCloud }

// myInvites son las invitaciones que la persona puede contestar, de todas las organizaciones.
func (s *Server) myInvites(ctx context.Context, user uuid.UUID) ([]NamedInvite, error) {
	if !s.invitesAccepted() {
		return nil, nil
	}
	rows, err := s.q.ListMyMemberInvites(rls.Maintenance(ctx, "invitaciones: las de quien mira, de todas las organizaciones"), user)
	if err != nil {
		return nil, err
	}
	out := make([]NamedInvite, len(rows))
	for i, r := range rows {
		out[i] = NamedInvite{ID: r.ID, Role: authz.Role(r.Role), Expires: expiry(r.ExpiresAt.Time), OrgSlug: r.OrgSlug, OrgName: r.OrgName, By: r.InvitedBy}
		out[i].AccessUntil, _ = accessDay(r.AccessExpiresAt)
		if r.ForAgent {
			out[i].Handle, out[i].Agent = r.Invitee, true
		}
		if r.ProjectSlug != "" {
			out[i].Project = r.ProjectName
		}
	}
	return out, nil
}

func sentInvite(id uuid.UUID, handle, kind, role string, expires time.Time) NamedInvite {
	return NamedInvite{ID: id, Handle: handle, Agent: kind == "agent", Role: authz.Role(role), Expires: expiry(expires)}
}

// expiry deja en cero el vencimiento de las que no vencen (las del directorio).
func expiry(t time.Time) time.Time {
	if time.Until(t) > 10*365*24*time.Hour {
		return time.Time{}
	}
	return t
}

// orgsWithoutProjects son las organizaciones de las que la persona es, sin ser dueña, y no ve ningún proyecto.
func (s *Server) orgsWithoutProjects(ctx context.Context, user uuid.UUID, visible []store.Project) []string {
	orgs, err := s.q.ListOrgsForUser(ctx, user)
	if err != nil {
		return nil
	}
	seen := map[uuid.UUID]bool{}
	for _, p := range visible {
		seen[p.OrgID] = true
	}
	var out []string
	for _, o := range orgs {
		if authz.Role(o.Role) != authz.RoleOwner && !seen[o.ID] {
			out = append(out, o.Name)
		}
	}
	return out
}

// invitedMessage es el aviso tras invitar. No dice «enviada»: el correo puede no salir.
func invitedMessage(handle string) string {
	return "Invitaste a @" + handle + ": la invitación quedó creada y la verá al entrar. Entra cuando la acepte."
}

// inviteNotice es la invitación que quedó por contestar al sumar a alguien, con su aviso.
type inviteNotice struct {
	Invitee string // a quién se invitó
	To      string // quién la contesta: la persona, o el responsable del agente
	// Dest lleva el id de la invitación: hay un aviso por invitación, así que otra tras un rechazo vuelve a avisar.
	Dest string
	// Event solo lleva identificadores y no tiene botones: se acepta o rechaza en la página de su enlace.
	Event notify.Event
}

// inviteDest es el destino del aviso de una invitación: el que se publica y con el que después se cierra.
func inviteDest(id uuid.UUID) string { return "invitacion:" + id.String() }

// closeInviteNotice quita de pendientes el aviso de una invitación que ya se contestó o se retiró.
func (s *Server) closeInviteNotice(ctx context.Context, id uuid.UUID) {
	// Quien contesta desde fuera no tiene la organización en su alcance: se toca solo el aviso de esta invitación.
	err := s.q.ResolveInviteNotice(rls.Maintenance(ctx, "invitaciones: cerrar el aviso de una ya atendida"), store.ResolveInviteNoticeParams{
		Invite: id, Kind: string(notify.KindAccess), Subject: "acceso " + inviteDest(id),
	})
	if err != nil {
		slog.Warn("cuentas: no se pudo cerrar el aviso de la invitación", "error", err)
	}
}

// pendingNotice dice si sumar a `handle` dejó una invitación (la organización, o `project` para alguien de fuera).
func (s *Server) pendingNotice(ctx context.Context, by store.User, org store.Organization, project *store.Project, handle string) (inviteNotice, bool) {
	if !s.invitesAccepted() {
		return inviteNotice{}, false
	}
	u, err := s.q.GetUserByHandle(ctx, strings.ToLower(strings.TrimSpace(handle)))
	if err != nil {
		return inviteNotice{}, false
	}
	key := store.GetPendingMemberInviteParams{OrgID: org.ID, UserID: u.ID}
	where := "a la organización @" + org.Slug
	if project != nil {
		key.ProjectID, where = &project.ID, "al proyecto "+ui.FullName(org.Slug, project.Slug)
	}
	inv, err := s.q.GetPendingMemberInvite(ctx, key)
	if err != nil {
		return inviteNotice{}, false
	}
	n := inviteNotice{Invitee: u.Handle, To: u.Handle, Dest: inviteDest(inv.ID)}
	title := "Te invitaron " + where
	if u.Kind == "agent" {
		title, n.To = "Invitaron a tu agente @"+u.Handle+" "+where, ""
		if u.ResponsibleUserID != nil {
			if owner, err := s.q.GetUser(ctx, *u.ResponsibleUserID); err == nil {
				n.To = owner.Handle
			}
		}
	}
	n.Event = notify.Event{Title: title, Href: "/orgs#invitaciones", Mail: notify.CatInvite,
		Body: "@" + by.Handle + " ofrece el rol de " + authz.Role(inv.Role).Label() + ". Se acepta o se rechaza en Organizaciones."}
	return n, true
}

// JoinAskVM es la pantalla de quien entró por SSO en una organización de la que no es: entrar no acepta nada.
type JoinAskVM struct {
	AuthPage
	Org store.Organization
	// Invite es lo que puede aceptar; nil si rechazó una hace poco.
	Invite *store.OrgMemberInvite
	// Mine: la sesión abierta es la de la cuenta invitada y el botón acepta aquí mismo. Other es otra cuenta con sesión.
	Mine  bool
	Other string
	// Handle es la cuenta invitada y Contact, a quién escribir: quien solo entraba por SSO pide el acceso a la administración.
	Handle, Contact string
}

// askToJoin no suma ni abre sesión: la invitación queda pendiente hasta que la persona la acepte con su cuenta.
func (s *Server) askToJoin(w http.ResponseWriter, r *http.Request, org store.Organization, current store.User, out auth.SSOOutcome) {
	vm := JoinAskVM{AuthPage: AuthPage{Title: "Entrar en " + org.Name, Origin: s.origin}, Org: org, Invite: out.Invite,
		Handle: out.User.Handle, Contact: s.cfg.AbuseContact}
	switch current.ID {
	case uuid.Nil:
	case out.User.ID:
		vm.Mine = true
	default:
		vm.Other = current.Handle
	}
	noStore(w)
	s.render(w, r, http.StatusOK, joinAskPage(vm))
}

func (s *Server) orgAnswerInvite(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if !s.formOrFail(w, r) {
		return
	}
	id, idErr := uuid.Parse(formVal(r, "id"))
	answer := formVal(r, "respuesta")
	if idErr != nil || (answer != "aceptar" && answer != "rechazar") {
		s.notFound(w, r)
		return
	}
	if err != nil { // lo mismo que con una organización que existe y no te invitó
		s.finish(w, r, "/orgs", &accounts.Error{Kind: accounts.KindNotFound, Msg: accounts.InviteGone}, "")
		return
	}
	inv, err := s.accounts.AnswerInvite(r.Context(), c, org, id, answer == "aceptar", authz.Role(formVal(r, "rol")))
	if err == nil {
		s.closeInviteNotice(r.Context(), id)
	}
	// El aviso de cuota lleva al plan de la organización, que quien está invitado no puede abrir.
	if accounts.KindOf(err) == accounts.KindQuota {
		err = &accounts.Error{Kind: accounts.KindConflict, Msg: "No quedan plazas en el plan de " + org.Name + ": pide a quien te invitó que haga sitio."}
	}
	to, msg := "/orgs", "Invitación rechazada."
	switch {
	case answer != "aceptar" || err != nil:
	case inv.ProjectID != nil:
		msg = "Ya tienes acceso al proyecto de " + org.Name + "."
		// Quien no es de la organización no la tiene en su alcance de esta petición: se lee solo el proyecto recién aceptado.
		if p, perr := s.q.GetProjectByID(rls.Maintenance(r.Context(), "invitaciones: el proyecto que se acaba de aceptar"), *inv.ProjectID); perr == nil {
			to, msg = "/"+org.Slug+"/"+p.Slug, "Ya tienes acceso al proyecto "+ui.FullName(org.Slug, p.Slug)+"."
		}
	default:
		to, msg = "/proyectos", "Ya eres de "+org.Name+"."
	}
	s.finish(w, r, to, err, msg)
}

func (s *Server) orgInviteWithdraw(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.accounts.RevokeMemberInvite(r.Context(), c, org, id)
	if err == nil {
		s.closeInviteNotice(r.Context(), id)
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/miembros", err, "Invitación retirada.")
}

func (s *Server) projInviteWithdraw(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.accounts.RevokeProjectInvite(r.Context(), c, ref.Project, id)
	if err == nil {
		s.closeInviteNotice(r.Context(), id)
	}
	s.finish(w, r, ref.Base()+"/ajustes/acceso", err, "Invitación retirada.")
}
