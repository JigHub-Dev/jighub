package web

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/enclaro"
	"jighub/internal/notify"
	"jighub/internal/politica"
	"jighub/internal/store"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// projectCaller exige una cuenta que ya entró (los ajustes nunca son anónimos) y devuelve quien pide.
func (s *Server) projectCaller(w http.ResponseWriter, r *http.Request, u *store.User) (accounts.Caller, bool) {
	if u == nil {
		s.toLogin(w, r)
		return accounts.Caller{}, false
	}
	return accounts.Caller{Actor: authz.ActorOf(*u), IP: clientIP(r)}, true
}

// settingsBase arma lo común de las pantallas de ajustes de proyecto. Pide el rol de mantenedor para verlas.
func (s *Server) settingsBase(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, tab, title string) (vbase.ProjectSettingsVM, accounts.Caller, bool) {
	c, ok := s.projectCaller(w, r, u)
	if !ok {
		return vbase.ProjectSettingsVM{}, c, false
	}
	ctx := r.Context()
	res := authz.ProjectRes(ref.Project)
	if !s.authz.Can(ctx, c.Actor, authz.ProjectSettings, res) {
		s.fail(w, r, http.StatusForbidden, "Los ajustes son de mantenedores", "Pídele el rol de mantenedor a quien es dueño del proyecto.")
		return vbase.ProjectSettingsVM{}, c, false
	}
	vm := vbase.ProjectSettingsVM{Ref: ref, Tab: tab, AllRoles: authz.Roles}
	vm.Page = vbase.Page{Title: title + " · " + ref.Project.Name, User: u, Proj: &ref, Active: "ajustes", CanSettings: true,
		Crumbs: []vbase.Crumb{{Label: ref.Project.Name, Href: ref.Base()}, {Label: "Ajustes", Href: ref.Base() + "/ajustes"}, {Label: title}}}
	vm.FlashKind, vm.Flash = s.avisoTake(w, r)
	vm.MyRole, _ = s.authz.ProjectRole(ctx, c.Actor, res)
	vm.CanAccess = s.authz.Can(ctx, c.Actor, authz.ProjectAccess, res)
	vm.OrgRole, _ = s.authz.OrgRole(ctx, c.Actor, ref.Org.ID)
	vm.CanPush = s.pushOffered(ctx, ref)
	return vm, c, true
}

// closingInJig se avisa mientras jig no confirma un cierre.
const closingInJig = vbase.ClosingLabel + "."

// Lo que se dice cuando en jig no es como dice la visibilidad de este registro.
const (
	replacedNote      = "Este registro está desligado de jig: se decidió que el proyecto que hay ahora con su nombre es otro. Puedes borrarlo sin tocar ese."
	closedByOtherNote = "Aquí es público, pero en jig sigue cerrado: otra organización de esta instalación registró el mismo proyecto de jig y no lo tiene público."
	openByOtherNote   = "Aquí no es público, pero en jig está abierto: otra organización de esta instalación registró el mismo proyecto de jig y lo tiene público."
)

// jigNote es lo que hay que saber de cómo está el proyecto en jig; vacío si coincide con lo que dice este registro.
func (s *Server) jigNote(ctx context.Context, p store.Project) string {
	switch {
	case accounts.Replaced(p.JigdProject):
		return replacedNote
	case p.Visibility != authz.VisPublic && s.accounts.ClosePending(ctx, p.JigdProject):
		return closingInJig
	}
	// En modo privado jig no tiene nada público: no es que lo cerrara otra organización.
	if p.Visibility == authz.VisPublic {
		if private, err := politica.PrivateMode(ctx, s.q); err == nil && private {
			return ""
		}
	}
	public, err := s.accounts.JigPublic(ctx, p.JigdProject)
	switch {
	case err != nil:
		slog.ErrorContext(ctx, "visibilidad: no se pudo leer cómo está en jig", "proyecto", p.JigdProject, "error", err)
	case p.Visibility == authz.VisPublic && !public:
		return closedByOtherNote
	case p.Visibility != authz.VisPublic && public:
		return openByOtherNote
	}
	return ""
}

func (s *Server) projSettings(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, _, ok := s.settingsBase(w, r, ref, u, "general", "General")
	if !ok {
		return
	}
	rules, err := accounts.RulesOfOrg(r.Context(), s.q, ref.Project.OrgID)
	if err != nil { // la base lo rechaza igual al guardar
		s.logErr(r, err)
	}
	for _, v := range []vbase.VisOpt{
		{Value: authz.VisPrivate, Label: "Privado", Hint: "Solo quien tiene acceso al proyecto (y los dueños de la organización)."},
		{Value: authz.VisInternal, Label: "Interno", Hint: "Toda la organización lo lee; fuera de ella, nadie."},
		{Value: authz.VisPublic, Label: "Público", Hint: "Cualquiera lo lee, también sin cuenta. " + enclaro.AlHacerPublico + " Comentar y proponer cambios pide cuenta. En una organización, solo si es pública."},
	} {
		v.Checked = v.Value == ref.Project.Visibility
		if v.Value == authz.VisPublic && ref.Org.Private && !v.Checked && !s.isOwnSpace(r.Context(), *u, ref.Org.ID) {
			v.Disabled, v.Hint = true, "Cualquiera lo lee, también sin cuenta. Antes hay que hacer pública la organización "+ref.Org.Name+"."
			s.visSwitchLink(r.Context(), &v, *u, ref.Org, ref.Base()+"/ajustes")
		}
		if !v.Checked && !accounts.VisibilityAllowed(rules, v.Value) {
			v.Disabled, v.Hint, v.Link = true, "No la admiten las reglas de "+ref.Org.Name+".", ""
		}
		if !v.Checked && accounts.CheckInstanceVisibility(r.Context(), s.q, v.Value) != nil {
			v.Disabled, v.Hint, v.Link = true, "No la admite el tope de esta instalación.", ""
		}
		vm.Visibility = append(vm.Visibility, v)
	}
	vm.Badge = s.badgeVM(r.Context(), ref, vbase.VisLabel(r.Context(), ref.Project.Visibility, ref.Project.JigdProject))
	vm.Closing = s.jigNote(r.Context(), ref.Project)
	if accounts.Replaced(ref.Project.JigdProject) {
		vm.JigLink = ref.Base() + "/enlace"
	}
	s.render(w, r, http.StatusOK, vcuentas.ProjSettingsPage(vm))
}

func (s *Server) projSettingsSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	_, err := s.accounts.UpdateProject(r.Context(), c, ref.Project, formVal(r, "nombre"), formVal(r, "descripcion"))
	s.finish(w, r, ref.Base()+"/ajustes", err, "Ajustes guardados.")
}

func (s *Server) projVisibility(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	vis := formVal(r, "visibilidad")
	out, err := s.accounts.SetVisibility(r.Context(), c, ref.Project, vis, allowedSecrets(r)...)
	if s.claveStop(w, r, ref, u, err, "Cambiar la visibilidad", ref.Base()+"/ajustes") {
		return
	}
	if err == nil {
		if note := s.jigNote(r.Context(), out); note != "" {
			s.avisoSet(w, "aviso", note)
			http.Redirect(w, r, ref.Base()+"/ajustes", http.StatusSeeOther)
			return
		}
	}
	s.finish(w, r, ref.Base()+"/ajustes", err, "Visibilidad cambiada.")
}

func (s *Server) projAccess(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.renderProjAccess(w, r, ref, u, "", "")
}

func (s *Server) projLinkCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	until, err := accounts.ParseAccessDate(formVal(r, "caduca"))
	if err != nil {
		s.finish(w, r, ref.Base()+"/ajustes/acceso", err, "")
		return
	}
	token, inv, err := s.accounts.CreateLink(r.Context(), c, ref.Org, &ref.Project, linkSpec(r, until))
	if err != nil {
		s.finish(w, r, ref.Base()+"/ajustes/acceso", err, "")
		return
	}
	s.renderProjAccess(w, r, ref, u, strings.TrimRight(s.cfg.BaseURL, "/")+"/invitacion/"+token, linkValidity(inv))
}

func (s *Server) projLinkRevoke(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/acceso", s.accounts.RevokeProjectLink(r.Context(), c, ref.Project, id), "Invitación anulada.")
}

func (s *Server) renderProjAccess(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, newLink, newValid string) {
	vm, _, ok := s.settingsBase(w, r, ref, u, "acceso", "Acceso")
	if !ok {
		return
	}
	ctx := r.Context()
	rows, err := s.q.ListProjectRoles(ctx, ref.Project.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los accesos", err.Error())
		return
	}
	teams, teamsErr := s.q.ListTeams(ctx, ref.Org.ID)
	for _, x := range rows {
		row := vbase.ProjectRoleRow{ID: x.ID, Role: authz.Role(x.Role)}
		row.Expires, row.ExpiresValue = accessDay(x.ExpiresAt)
		row.Next = authz.Role(x.NextRole)
		if x.TeamID != nil {
			row.Kind, row.Handle, row.Name = "team", x.TeamSlug, x.TeamName
			below, _ := subteams(teams, *x.TeamID)
			fed, _ := s.q.ListProviderFedTeams(ctx, *x.TeamID) // solo anota la fila
			filled := map[uuid.UUID]bool{}
			for _, t := range fed {
				filled[t.ID] = true
			}
			var names []string
			for _, t := range below {
				if filled[t.ID] {
					t.Name += " (lo llena el proveedor de identidad)"
				}
				names = append(names, t.Name)
			}
			row.Inherit = strings.Join(names, ", ")
		} else {
			row.Kind, row.Handle, row.Name = x.UserKind, x.UserHandle, x.UserName
			if row.Kind == "person" {
				row.Kind = "user"
			}
		}
		vm.Roles = append(vm.Roles, row)
	}
	if teamsErr == nil {
		for _, t := range teams {
			vm.Teams = append(vm.Teams, store.Team{ID: t.ID, OrgID: t.OrgID, Slug: t.Slug, Name: t.Name, Description: t.Description})
		}
	}
	if err := s.projCustomRoles(r, ref, &vm); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los accesos", err.Error())
		return
	}
	vm.ByInvite = s.invitesAccepted()
	vm.NewLink, vm.NewValid = newLink, newValid
	if newLink != "" {
		noStore(w)
	}
	if vm.CanAccess {
		vm.Links = s.linkRows(ctx, ref.Org.ID, &ref.Project.ID)
		vm.LinkSignup = s.linkSignupNote(r.Context(), *u)
		pending, _ := s.q.ListProjectMemberInvites(ctx, ref.Project.ID)
		for _, i := range pending {
			row := sentInvite(i.ID, i.Handle, i.Kind, i.Role, i.ExpiresAt.Time)
			row.AccessUntil, _ = accessDay(i.AccessExpiresAt)
			vm.Pending = append(vm.Pending, row)
		}
	}
	s.render(w, r, http.StatusOK, vcuentas.ProjAccessPage(vm))
}

func (s *Server) projAccessUser(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	handle, role := strings.TrimPrefix(formVal(r, "usuario"), "@"), authz.Role(formVal(r, "rol"))
	until, err := accounts.ParseAccessDate(formVal(r, "caduca"))
	if err != nil {
		s.finish(w, r, ref.Base()+"/ajustes/acceso", err, "")
		return
	}
	err = s.accounts.SetProjectUserRoleUntil(r.Context(), c, ref.Project, handle, role, until)
	msg := "Acceso guardado."
	if n, invited := s.pendingNotice(r.Context(), *u, ref.Org, &ref.Project, handle); err == nil && invited {
		msg = invitedMessage(n.Invitee)
		s.evAccess(r.Context(), *u, n.To, ref.Org.ID, n.Dest, n.Event)
	} else if err == nil {
		s.evAccess(r.Context(), *u, handle, ref.Org.ID, "proyecto:"+ref.Project.ID.String(), notify.Event{Href: ref.Base(),
			Title: "Te dieron acceso a " + ui.FullName(ref.Org.Slug, ref.Project.Slug), Body: "@" + u.Handle + " te dio el rol de " + role.Label() + "."})
	}
	if err == nil {
		if target, tErr := s.q.GetUserByHandle(r.Context(), handle); tErr == nil {
			msg += s.tokensInherit(r.Context(), &ref.Project.ID, target.ID)
		}
	}
	s.finish(w, r, ref.Base()+"/ajustes/acceso", err, msg)
}

func (s *Server) projAccessTeam(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(formVal(r, "equipo"))
	if err != nil {
		s.finish(w, r, ref.Base()+"/ajustes/acceso", &accounts.Error{Kind: accounts.KindInvalid, Msg: "Elige un equipo."}, "")
		return
	}
	err = s.accounts.SetProjectTeamRole(r.Context(), c, ref.Project, id, authz.Role(formVal(r, "rol")))
	msg := "Acceso guardado."
	if err == nil {
		fed, _ := s.q.ListProviderFedTeams(r.Context(), id) // es un aviso: el acceso ya está dado
		var filled []string
		for _, t := range fed {
			if t.ID != id {
				filled = append(filled, t.Name)
			}
		}
		if len(filled) > 0 {
			msg += " Ojo: lo heredan también quienes el proveedor de identidad ponga en " + strings.Join(filled, ", ") + "."
		}
		members, _ := s.q.ListTeamReachMembers(r.Context(), id)
		var ids []uuid.UUID
		for _, m := range members {
			ids = append(ids, m.ID)
		}
		msg += s.tokensInherit(r.Context(), &ref.Project.ID, ids...)
	}
	s.finish(w, r, ref.Base()+"/ajustes/acceso", err, msg)
}

func (s *Server) projLeave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok {
		return
	}
	s.finish(w, r, "/proyectos", s.accounts.LeaveProject(r.Context(), c, ref.Project), "Dejaste el proyecto.")
}

func (s *Server) projAccessRemove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/acceso", s.accounts.RemoveProjectRole(r.Context(), c, ref.Project, id), "Acceso quitado.")
}
