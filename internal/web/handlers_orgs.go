package web

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/config"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func (s *Server) orgsView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	vm := vcuentas.OrgsVM{Page: s.pageFor(w, r, u, textos.ComunOrganizaciones.T(ctx), "orgs", vbase.Crumb{Label: textos.ComunOrganizaciones.T(ctx)}), CanCreate: u.IsInstanceAdmin || s.cfg.OpenOrgs}
	s.ensureSpace(ctx, u)
	rows, err := s.q.ListOrgsForUser(ctx, u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosOrgs.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	flags, err := s.q.ListMyOrgFlags(ctx, u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosOrgs.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	mine := map[uuid.UUID]store.ListMyOrgFlagsRow{}
	for _, f := range flags {
		mine[f.OrgID] = f
	}
	for _, o := range rows {
		n, _ := s.q.CountOrgProjects(ctx, o.ID)
		f := mine[o.ID]
		personal := s.isOwnSpace(ctx, u, o.ID)
		vm.OwnSpace = vm.OwnSpace || personal
		vm.Rows = append(vm.Rows, vcuentas.OrgRow{Org: store.Organization{ID: o.ID, Slug: o.Slug, Name: o.Name, CreatedAt: o.CreatedAt}, Role: authz.Role(o.Role), Projects: int(n),
			Personal:  personal,
			OnProfile: f.OnProfile, OwnerOffered: f.OwnerOffered, OfferedBy: f.OfferedBy})
	}
	if vm.Invited, err = s.myInvites(ctx, u.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosInvitaciones.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	if vm.Transfers, err = s.incomingTransfers(ctx, u.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosTraspasos.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	s.render(w, r, http.StatusOK, vcuentas.OrgsPage(vm))
}

func (s *Server) orgCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	org, err := s.accounts.CreateOrg(r.Context(), c, formVal(r, "slug"), formVal(r, "nombre"), orgPrivateChoice(r))
	if err != nil {
		s.finish(w, r, "/orgs", err, "")
		return
	}
	if s.billing.Enabled() { // en la nube nace en el plan Gratis: el aviso enlaza sus límites
		s.finish(w, r, "/orgs/"+org.Slug+"/proyectos", nil, textos.OrgCOrgCreadaGratis.T(r.Context())+ui.FlashLinkSep+s.billingBack(org))
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/proyectos", nil, textos.OrgCOrgCreada.T(r.Context()))
}

// needsOrg dice si, en la nube, a esta cuenta le falta crear su organización para poder tener proyectos. ctx tiene que ver
// todas las organizaciones (rutas de mantenimiento).
func (s *Server) needsOrg(ctx context.Context, u store.User) bool {
	if s.cfg.Mode != config.ModeCloud || !(s.cfg.OpenOrgs || u.IsInstanceAdmin) {
		return false
	}
	orgs, err := s.q.ListOrgsForUser(ctx, u.ID)
	if err == nil && len(orgs) == 0 {
		s.ensureSpace(ctx, u)
		orgs, err = s.q.ListOrgsForUser(ctx, u.ID)
	}
	return err == nil && len(orgs) == 0
}

func (s *Server) loadOrg(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, authz.Role, bool) {
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil {
		s.notFound(w, r)
		return org, authz.RoleNone, false
	}
	if s.strongAuthWall(w, r, org, c.Actor) { // política «exigir 2FA o passkey» (dospasos.go)
		return org, authz.RoleNone, false
	}
	if !s.authz.Can(ctx, c.Actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		s.notFound(w, r)
		return org, authz.RoleNone, false
	}
	role, _ := s.authz.OrgRole(ctx, c.Actor, org.ID)
	return org, role, true
}

func (s *Server) orgBase(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org store.Organization, role authz.Role, tab, title string) vbase.OrgVM {
	ctx := r.Context()
	duties, _ := s.q.ListMemberDuties(ctx, store.ListMemberDutiesParams{OrgID: org.ID, UserID: u.ID})
	vm := s.orgFlags(ctx, c, org, role, tab, duties)
	vm.Page = s.pageFor(w, r, u, title+" · "+org.Name, "orgs", vbase.Crumb{Label: textos.ComunOrganizaciones.T(ctx), Href: "/orgs"}, vbase.Crumb{Label: org.Name, Href: "/orgs/" + org.Slug}, vbase.Crumb{Label: title})
	return vm
}

// orgFlags es lo que decide qué secciones de la organización se enseñan, sin armar la página.
func (s *Server) orgFlags(ctx context.Context, c accounts.Caller, org store.Organization, role authz.Role, tab string, duties []string) vbase.OrgVM {
	return vbase.OrgVM{
		HasDuty: len(duties) > 0,
		Org:     org, Role: role, Tab: tab,
		CanManage:  s.authz.Can(ctx, c.Actor, authz.OrgMembersManage, authz.OrgRes(org.ID)),
		CanTeams:   s.authz.Can(ctx, c.Actor, authz.OrgTeamsManage, authz.OrgRes(org.ID)),
		CanBilling: s.billing.Enabled() && s.authz.Can(ctx, c.Actor, authz.OrgBillingRead, authz.OrgRes(org.ID)),
		Roles:      []authz.Role{authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer, authz.RoleOwner},
	}
}

func (s *Server) orgHome(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	// Sin esto, la redirección contestaría también por una organización que no se ve o que no existe.
	if _, _, err := s.com.OrgTarget(r.Context(), c.Actor, r.PathValue("org"), community.TieNone); err != nil {
		s.targetFail(w, r, err)
		return
	}
	http.Redirect(w, r, "/orgs/"+vbase.Escape(r.PathValue("org"))+"/proyectos", http.StatusSeeOther)
}

// ---- proyectos de la organización ----

func (s *Server) orgProjects(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	vm := s.orgBase(w, r, u, c, org, role, "proyectos", textos.ComunProyectos.T(ctx))
	visible, err := s.authz.ReadableProjects(ctx, c.Actor)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosProyectos.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	var own []store.Project
	for _, p := range visible {
		if p.OrgID == org.ID {
			own = append(own, p)
		}
	}
	several := len(own) > 1
	own, filter, props, err := s.orgPropertyFilter(r, org.ID, own)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosProyectos.T(ctx), textos.OrgCRecargaPagina.T(ctx))
		return
	}
	vm.Filter = filter
	for _, p := range own {
		pr, _ := s.authz.ProjectRole(ctx, c.Actor, authz.ProjectRes(p))
		vm.CanCopySettings = vm.CanCopySettings || several && pr.AtLeast(authz.RoleMaintainer)
		vm.Projects = append(vm.Projects, vbase.OrgProjectRow{Jig: p.JigdProject, Name: p.Name, Href: "/" + org.Slug + "/" + p.Slug, Visibility: p.Visibility, Role: pr, Props: props[p.ID].Set, Missing: props[p.ID].Missing})
	}
	if s.authz.Can(ctx, c.Actor, authz.OrgProjectCreate, authz.OrgRes(org.ID)) && s.mayRegisterProjects(c) {
		if names, err := s.jd.Projects(ctx); err == nil {
			if vm.Unregister, err = s.accounts.Registrable(ctx, org, names); err != nil {
				s.logErr(r, err)
			}
			sort.Strings(vm.Unregister)
		}
	}
	vm.CanNewProject = s.authz.Can(ctx, c.Actor, authz.OrgProjectCreate, authz.OrgRes(org.ID))
	s.render(w, r, http.StatusOK, vcuentas.OrgProjectsPage(vm))
}

// mayRegisterProjects: registrar un proyecto que jigd ya tiene es poder leerlo, así que solo lo hace (y solo ve la lista) la
// administración de la instalación, en los dos modos.
func (s *Server) mayRegisterProjects(c accounts.Caller) bool {
	return c.Actor.Admin
}

func (s *Server) orgProjectCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	back := "/orgs/" + org.Slug + "/proyectos"
	if !s.mayRegisterProjects(c) {
		s.finish(w, r, back, errString(textos.OrgAErrRegisterAdmin.T(r.Context())), "")
		return
	}
	jigd := formVal(r, "jigd")
	exists := false
	if names, err := s.jd.Projects(r.Context()); err == nil {
		for _, n := range names {
			exists = exists || n == jigd
		}
	}
	if !exists {
		s.finish(w, r, back, errString(textos.OrgCProyectoNoEnJigd.T(r.Context())), "")
		return
	}
	slug := formVal(r, "slug")
	if slug == "" {
		slug = jigd
	}
	p, err := s.accounts.CreateProject(r.Context(), c, org, slug, formVal(r, "nombre"), formVal(r, "descripcion"), jigd, formVal(r, "visibilidad"))
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	s.finish(w, r, "/"+org.Slug+"/"+p.Slug+"/ajustes/acceso", nil, textos.OrgCProyectoRegistrado.T(r.Context()))
}

// ---- miembros e invitaciones ----

func (s *Server) orgMembers(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	s.renderMembers(w, r, u, c, org, role, "", "")
}

func (s *Server) renderMembers(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org store.Organization, role authz.Role, newInvite, newValid string) {
	ctx := r.Context()
	vm := s.orgBase(w, r, u, c, org, role, "miembros", textos.OrgCMiembros.T(ctx))
	rows, err := s.q.ListOrgMembers(ctx, org.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosMiembros.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	// Un rol o un tipo que no existen en la dirección se ignoran: el formulario solo ofrece los que hay.
	f := accounts.MemberFilter{Text: r.URL.Query().Get("q"), Role: r.URL.Query().Get("rol"), Kind: r.URL.Query().Get("tipo")}
	if r.Method != http.MethodGet || f.Valid() != nil {
		f = accounts.MemberFilter{}
	}
	vm.MemberFilter, vm.MemberTotal = f, len(rows)
	for _, m := range rows {
		if !f.Matches(m.Handle, m.DisplayName, m.Kind, m.Role) {
			continue
		}
		vm.Members = append(vm.Members, vbase.MemberRow{UserID: m.UserID, Handle: m.Handle, Name: m.DisplayName, Kind: m.Kind, Role: authz.Role(m.Role), Joined: m.CreatedAt.Time, Self: m.UserID == u.ID, OwnerPending: m.OwnerPending, FromDirectory: m.FromDirectory})
	}
	if role == authz.RoleOwner {
		n, err := s.q.CountOrgOwners(ctx, org.ID)
		vm.SoleOwner = err == nil && n == 1
		vm.Alone = vm.SoleOwner && !slices.ContainsFunc(rows, func(m store.ListOrgMembersRow) bool { return m.UserID != u.ID && m.Kind == "person" })
		// La de la instalación y el espacio propio no se borran.
		vm.CanDelete = vm.Alone && org.ID != s.org.ID && !s.isOwnSpace(ctx, u, org.ID)
	}
	vm.ByInvite = s.invitesAccepted()
	vm.MarkAll = r.Method == http.MethodGet && r.URL.Query().Get("marcar") == "todos"
	if vm.CanTeams {
		teams, err := s.q.ListTeams(ctx, org.ID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosEquipos.T(r.Context()), idioma.Mensaje(r.Context(), err))
			return
		}
		for _, t := range teams {
			vm.BulkTeams = append(vm.BulkTeams, vbase.TeamLink{ID: t.ID, Slug: t.Slug, Name: t.Name})
		}
	}
	vm.CanVeto = c.Actor.IsHuman() && s.authz.Can(ctx, c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) &&
		s.authz.Can(ctx, c.Actor, authz.OrgMembersManage, authz.OrgRes(org.ID))
	vm.Providers = s.providerLinks("")
	if vm.CanManage || vm.CanVeto {
		ids := make([]uuid.UUID, len(vm.Members))
		for i, m := range vm.Members {
			ids[i] = m.UserID
		}
		left := s.leftBehind(ctx, c.Actor, leftQuery{Accounts: ids, Org: &org.ID, Keys: true})
		for i := range vm.Members {
			vm.Members[i].Left = left[vm.Members[i].UserID]
		}
	}
	if vm.CanManage {
		pending, err := s.q.ListOrgMemberInvites(ctx, org.ID)
		if err != nil {
			s.logErr(r, err)
			vm.PendingUnread = true
		}
		for _, i := range pending {
			vm.Pending = append(vm.Pending, sentInvite(i.ID, i.Handle, i.Kind, i.Role, i.ExpiresAt.Time))
		}
		if vm.ByInvite {
			expired, err := s.q.ListExpiredOrgMemberInvites(ctx, org.ID)
			if err != nil {
				s.logErr(r, err)
				vm.PendingUnread = true
			}
			for _, i := range expired {
				row := sentInvite(i.ID, i.Handle, i.Kind, i.Role, i.ExpiresAt.Time)
				row.Expired = true
				vm.Pending = append(vm.Pending, row)
			}
			vm.AcceptHint = s.acceptHint(ctx)
			vm.InviteUsage = s.usoInvitaciones(ctx, c, org.ID)
		}
		vm.Invites, vm.InvitesUnread = s.linkRows(ctx, org.ID, nil)
		vm.LinkSignup = s.linkSignupNote(r.Context(), u)
	}
	vm.NewInvite, vm.NewValid = newInvite, newValid
	if newInvite != "" {
		noStore(w)
	}
	s.render(w, r, http.StatusOK, vcuentas.OrgMembersPage(vm))
}

func (s *Server) orgMemberAdd(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	handle, role := strings.TrimPrefix(formVal(r, "usuario"), "@"), authz.Role(formVal(r, "rol"))
	target, _ := s.q.GetUserByHandle(r.Context(), handle)
	if s.ownerChange(r.Context(), org.ID, target.ID, role) && !s.requireConfirmed(w, r, u) {
		return
	}
	msg, err := s.addOrgMember(r, u, c, org, target.ID, handle, role)
	s.finish(w, r, "/orgs/"+org.Slug+"/miembros", err, msg)
}

// addOrgMember suma (o invita) a una cuenta, avisa a quien toque y devuelve el mensaje para quien lo pidió.
func (s *Server) addOrgMember(r *http.Request, u store.User, c accounts.Caller, org store.Organization, targetID uuid.UUID, handle string, role authz.Role) (string, error) {
	msg := textos.OrgCMiembroAnadido.T(r.Context())
	if role == authz.RoleOwner && targetID != u.ID {
		msg = textos.OrgCAnadidoMantenedor.T(r.Context())
	}
	err := s.accounts.AddMember(r.Context(), c, org, handle, role)
	if n, invited := s.pendingNotice(r.Context(), u, org, nil, handle); err == nil && invited {
		msg = s.invitedNoticeMessage(r.Context(), n)
		// El aviso de acceso es la invitación: decir «Te añadieron» a quien solo está invitado sería falso.
		s.evAccess(r.Context(), u, n.To, org.ID, n.Dest, n.Event)
	} else if err == nil && role == authz.RoleOwner { // entra como mantenedor y el cargo de dueño lo acepta
		s.evOwnerOffer(r.Context(), u, org, handle, textos.OrgCTeAnadieronOrg.T(s.noticeLang(r.Context(), handle), org.Slug))
	} else if err == nil {
		lctx := s.noticeLang(r.Context(), handle)
		s.evAccess(r.Context(), u, handle, org.ID, "organizacion:"+org.ID.String(), notify.Event{Href: "/" + org.Slug,
			Title: textos.OrgCTeAnadieronOrg.T(lctx, org.Slug), Body: textos.OrgCTeDioElRol.T(lctx, u.Handle, role.LabelIn(lctx))})
	}
	if err == nil {
		msg += s.tokensInherit(r.Context(), nil, targetID)
	}
	return msg, err
}

func (s *Server) orgMemberRole(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	uid, err := uuid.Parse(r.PathValue("uid"))
	if !ok || !s.formOrFail(w, r) {
		return
	}
	if err != nil {
		s.notFound(w, r)
		return
	}
	role := authz.Role(formVal(r, "rol"))
	if s.ownerChange(r.Context(), org.ID, uid, role) && !s.requireConfirmed(w, r, u) {
		return
	}
	msg := textos.OrgCRolCambiado.T(r.Context())
	if old, _ := s.q.GetOrgMemberRole(r.Context(), store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: uid}); role == authz.RoleOwner && uid != u.ID && old != string(authz.RoleOwner) {
		msg = textos.OrgCPropuestaEnviada.T(r.Context())
	}
	err = s.accounts.SetMemberRole(r.Context(), c, org, uid, role)
	if err == nil && role == authz.RoleOwner { // si ya era dueño no quedó propuesta y no avisa
		if to, toErr := s.q.GetUser(r.Context(), uid); toErr == nil {
			s.evOwnerOffer(r.Context(), u, org, to.Handle, textos.OrgCTeProponenDueno.T(s.noticeLang(r.Context(), to.Handle), org.Slug))
		}
	}
	if err == nil {
		msg += s.tokensInherit(r.Context(), nil, uid)
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/miembros", err, msg)
}

// orgAnswerOwnership es la respuesta de la persona a «te proponen como dueña».
func (s *Server) orgAnswerOwnership(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if !s.formOrFail(w, r) {
		return
	}
	if err != nil {
		s.notFound(w, r)
		return
	}
	// Quien no es de la organización ve lo mismo que si no existiera.
	if _, err := s.q.GetOrgMemberRole(r.Context(), store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: c.Actor.ID}); err != nil {
		s.notFound(w, r)
		return
	}
	accept := formVal(r, "respuesta") == "aceptar"
	msg := textos.OrgCPropuestaRechazada.T(r.Context())
	if accept {
		msg = textos.OrgCAhoraEresDueno.T(r.Context(), org.Name)
	}
	s.finish(w, r, "/orgs", s.accounts.AnswerOwnership(r.Context(), c, org, accept), msg)
}

// orgOnProfile pone o quita una organización del perfil de quien lo pide.
func (s *Server) orgOnProfile(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if !s.formOrFail(w, r) {
		return
	}
	if err != nil {
		s.notFound(w, r)
		return
	}
	show := formVal(r, "mostrar") == "si"
	n, err := s.q.SetOrgOnProfile(r.Context(), store.SetOrgOnProfileParams{OrgID: org.ID, UserID: u.ID, OnProfile: show})
	if err == nil && n == 0 { // no es de ella: como si no existiera
		s.notFound(w, r)
		return
	}
	msg := textos.OrgCYaNoSaleEnPerfil.T(r.Context())
	if show {
		msg = textos.OrgCSaleEnPerfil.T(r.Context(), org.Name)
	}
	s.finish(w, r, "/orgs", err, msg)
}

func (s *Server) orgMemberRemove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	uid, err := uuid.Parse(r.PathValue("uid"))
	if !ok {
		return
	}
	if err != nil {
		s.notFound(w, r)
		return
	}
	if s.ownerChange(r.Context(), org.ID, uid, "") && !s.requireConfirmed(w, r, u) {
		return
	}
	to, msg := "/orgs/"+org.Slug+"/miembros", textos.OrgCMiembroQuitado.T(r.Context())
	err = s.accounts.RemoveMember(r.Context(), c, org, uid)
	if uid == u.ID && err == nil { // si no pudo salir, el motivo se lee donde pulsó
		to, msg = "/orgs", textos.OrgCSalisteOrg.T(r.Context())
	}
	s.finish(w, r, to, err, msg)
}

func (s *Server) orgInviteCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	token, inv, err := s.accounts.CreateLink(r.Context(), c, org, nil, linkSpec(r, nil))
	if err != nil {
		s.finish(w, r, "/orgs/"+org.Slug+"/miembros", err, "")
		return
	}
	s.renderMembers(w, r, u, c, org, role, strings.TrimRight(s.cfg.BaseURL, "/")+"/invitacion/"+token, linkValidity(r.Context(), inv))
}

// orgInviteRenew anula un enlace y enseña otro igual (accounts.RenewLink).
func (s *Server) orgInviteRenew(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	token, inv, err := s.accounts.RenewLink(r.Context(), c, org, nil, id)
	if err != nil {
		s.finish(w, r, "/orgs/"+org.Slug+"/miembros", err, "")
		return
	}
	s.renderMembers(w, r, u, c, org, role, strings.TrimRight(s.cfg.BaseURL, "/")+"/invitacion/"+token, linkValidity(r.Context(), inv))
}

func (s *Server) orgInviteRevoke(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	id, err := uuid.Parse(r.PathValue("id"))
	if !ok {
		return
	}
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/miembros", s.accounts.RevokeInvitation(r.Context(), c, org, id), textos.OrgCInvitacionAnulada.T(r.Context()))
}

// linkSpec es el enlace que pide el formulario; lo que no sea un número se rechaza en el servicio.
func linkSpec(r *http.Request, until *time.Time) accounts.LinkSpec {
	number := func(name string) int {
		v := strings.TrimSpace(formVal(r, name))
		if v == "" {
			return 0
		}
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > 1000 {
			return -1
		}
		return n
	}
	return accounts.LinkSpec{Role: authz.Role(formVal(r, "rol")), Note: formVal(r, "nota"), Uses: number("usos"),
		TTL: time.Duration(number("dias")) * 24 * time.Hour, AccessUntil: until}
}

// linkValidity dice cuántas veces y hasta cuándo sirve el enlace recién creado: se elige al crearlo.
func linkValidity(ctx context.Context, inv store.OrgInvitation) string {
	uses := textos.OrgCUnaSolaVez.T(ctx)
	if inv.MaxUses > 1 {
		uses = textos.OrgCParaUsos.T(ctx, int(inv.MaxUses))
	}
	return textos.OrgCValeYVence.T(ctx, uses, idioma.Dia(ctx, inv.ExpiresAt.Time.Local()))
}

// linkSignupNote dice a quien crea enlaces qué pasa con quien no tiene cuenta cuando su enlace no la crea como siempre: el de
// la administración de la instalación la crea siempre; los demás, con el registro abierto y algo que pruebe el correo
// (auth.invitedAccount). Vacío, el enlace la crea.
func (s *Server) linkSignupNote(ctx context.Context, creator store.User) string {
	policy := s.signupPolicy(ctx)
	switch open := policy == auth.SignupInvite || policy == auth.SignupOpen; {
	case open && (creator.IsInstanceAdmin || s.accessMail != nil || len(s.providerLinks("")) > 0):
		return ""
	case open:
		return textos.OrgCEnlaceSinCorreo.T(ctx)
	case creator.IsInstanceAdmin:
		return textos.OrgCEnlaceAdminCrea.T(ctx)
	}
	return textos.OrgCEnlaceRegistroCerrado.T(ctx)
}

// linkRows son los enlaces pendientes de la organización (project nil) o de un proyecto.
func (s *Server) linkRows(ctx context.Context, org uuid.UUID, project *uuid.UUID) (links []vbase.InviteRow, unread bool) {
	rows, err := s.q.ListInvitations(ctx, store.ListInvitationsParams{OrgID: org, ProjectID: project})
	if err != nil {
		slog.ErrorContext(ctx, "no se pudieron leer los enlaces de invitación", "error", err)
		unread = true
	}
	expired, err := s.q.ListExpiredInvitations(ctx, store.ListExpiredInvitationsParams{OrgID: org, ProjectID: project})
	if err != nil {
		slog.ErrorContext(ctx, "no se pudieron leer los enlaces caducados", "error", err)
		unread = true
	}
	live := len(rows)
	for _, i := range expired {
		rows = append(rows, store.ListInvitationsRow(i))
	}
	out := make([]vbase.InviteRow, 0, len(rows))
	for n, i := range rows {
		row := vbase.InviteRow{ID: i.ID, Role: authz.Role(i.Role), Note: i.Note, Expires: i.ExpiresAt.Time, By: i.CreatedHandle, Claimed: i.ClaimedHandle, Expired: n >= live}
		row.AccessUntil, _ = accessDayIn(ctx, i.AccessExpiresAt)
		row.Uses, row.Used = int(i.MaxUses), int(i.Uses)
		if i.Uses > 0 {
			if row.Joined, err = s.q.ListInvitationJoiners(ctx, i.ID); err != nil {
				slog.ErrorContext(ctx, "no se pudo leer quién entró con un enlace", "error", err)
			}
		}
		out = append(out, row)
	}
	return out, unread
}

// ---- equipos ----

func (s *Server) orgTeams(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	vm := s.orgBase(w, r, u, c, org, role, "equipos", textos.OrgCEquipos.T(r.Context()))
	rows, err := s.q.ListTeams(r.Context(), org.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosEquipos.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	vm.Teams = teamTree(rows)
	s.render(w, r, http.StatusOK, vcuentas.OrgTeamsPage(vm))
}

func (s *Server) orgTeamCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	t, err := s.accounts.CreateTeam(r.Context(), c, org, formVal(r, "slug"), formVal(r, "nombre"), formVal(r, "descripcion"))
	if err != nil {
		s.finish(w, r, "/orgs/"+org.Slug+"/equipos", err, "")
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/equipos/"+t.Slug, nil, textos.OrgCEquipoCreado.T(r.Context()))
}

func (s *Server) loadTeam(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, authz.Role, store.Team, bool) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return org, role, store.Team{}, false
	}
	t, err := s.q.GetTeamBySlug(r.Context(), store.GetTeamBySlugParams{OrgID: org.ID, Slug: r.PathValue("team")})
	if err != nil {
		s.notFound(w, r)
		return org, role, t, false
	}
	return org, role, t, true
}

func (s *Server) orgTeam(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, t, ok := s.loadTeam(w, r, c)
	if !ok {
		return
	}
	vm := s.orgBase(w, r, u, c, org, role, "equipos", textos.OrgCEquipos.T(r.Context()))
	vm.Crumbs = []vbase.Crumb{{Label: textos.ComunOrganizaciones.T(r.Context()), Href: "/orgs"}, {Label: org.Name, Href: "/orgs/" + org.Slug}, {Label: textos.OrgCEquipos.T(r.Context()), Href: "/orgs/" + org.Slug + "/equipos"}, {Label: t.Name}}
	members, err := s.q.ListTeamMembers(r.Context(), t.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosEquipo.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	vm.Team = &vbase.TeamVM{Team: t, Members: members}
	if err := s.teamNesting(r.Context(), c, vm.Team); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosEquipo.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	if err := s.teamJoining(r.Context(), u, c, vm.Team, vm.CanTeams); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosEquipo.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	if vm.Team.ReviewRule, err = s.accounts.TeamReviewRule(r.Context(), t.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosEquipo.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	// Es una ayuda para quien reparte acceso: si falla, la ficha se ve igual.
	if vm.Team.Manageable, err = s.accounts.ManagedTeamProjects(r.Context(), c, org, t.ID); err != nil {
		s.logErr(r, err)
	}
	s.render(w, r, http.StatusOK, vcuentas.OrgTeamPage(vm))
}

func (s *Server) orgTeamMemberAdd(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	handle := strings.TrimPrefix(formVal(r, "usuario"), "@")
	err := s.accounts.AddTeamMember(r.Context(), c, org, t.ID, handle)
	msg := textos.OrgCAnadidoAlEquipo.T(r.Context())
	if err == nil {
		if target, tErr := s.q.GetUserByHandle(r.Context(), handle); tErr == nil {
			msg += s.tokensInherit(r.Context(), nil, target.ID)
		}
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/equipos/"+t.Slug, err, msg)
}

func (s *Server) orgTeamMemberRemove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	uid, err := uuid.Parse(r.PathValue("uid"))
	if !ok {
		return
	}
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/equipos/"+t.Slug, s.accounts.RemoveTeamMember(r.Context(), c, org, t.ID, uid), textos.OrgCQuitadoDelEquipo.T(r.Context()))
}

func (s *Server) orgTeamLeave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok {
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/equipos/"+t.Slug, s.accounts.RemoveTeamMember(r.Context(), c, org, t.ID, u.ID), textos.OrgCSalisteEquipo.T(r.Context()))
}

func (s *Server) orgTeamDelete(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, t, ok := s.loadTeam(w, r, c)
	if !ok {
		return
	}
	err := s.accounts.DeleteTeam(r.Context(), c, org, t.ID)
	if err != nil {
		s.finish(w, r, "/orgs/"+org.Slug+"/equipos/"+t.Slug, err, "")
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/equipos", nil, textos.OrgCEquipoBorrado.T(r.Context()))
}

// ---- agentes de la organización ----

func (s *Server) orgAgents(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	vm := s.orgBase(w, r, u, c, org, role, "agentes", textos.ComunAgentes.T(ctx))
	vm.Agents = vbase.AgentsVM{Base: "/orgs/" + org.Slug + "/agentes", Org: &org, Roles: []authz.Role{authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer}}
	agents, err := s.q.ListAgentsOfOrg(ctx, &org.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoLeimosAgentes.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	for _, a := range agents {
		row := vbase.AgentRow{User: a, Responsible: org.Name}
		if s.authz.Can(ctx, c.Actor, authz.AgentManage, authz.AgentRes(a)) {
			row.Href = "/orgs/" + org.Slug + "/agentes/" + a.Handle
		}
		vm.Agents.Agents = append(vm.Agents.Agents, row)
	}
	s.summarizeAgents(r, c, vm.Agents.Agents)
	vm.Agents.Needs, vm.Agents.OnlyNeeds = s.agentsDay(r, u, vm.Agents.Agents), r.URL.Query().Get("ver") == "atencion"
	vm.CanTeams = s.authz.Can(ctx, c.Actor, authz.OrgAgentCreate, authz.OrgRes(org.ID))
	vm.Agents.CanCreate = vm.CanTeams
	if vm.CanTeams {
		s.proyectosDeAlta(r, u, c, &vm.Agents)
	}
	s.render(w, r, http.StatusOK, vcuentas.OrgAgentsPage(vm))
}

func (s *Server) orgAgentCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	x, why, ok := s.pedidoDeAlta(w, r, u, c, &org)
	if !ok {
		return
	}
	if why != "" {
		s.finish(w, r, "/orgs/"+org.Slug+"/agentes", &accounts.Error{Kind: accounts.KindForbidden, Msg: why}, "")
		return
	}
	a, err := s.accounts.CreateAgent(r.Context(), c, accounts.AgentInput{Handle: formVal(r, "handle"), DisplayName: formVal(r, "nombre"), Bio: formVal(r, "bio"), Org: &org, OrgRole: authz.Role(formVal(r, "rol"))})
	if err != nil {
		s.finish(w, r, "/orgs/"+org.Slug+"/agentes", err, "")
		return
	}
	s.terminarAlta(w, r, u, c, a, "/orgs/"+org.Slug+"/agentes/"+a.Handle, x, textos.OrgCAgenteCreado.T(r.Context()))
}
