package web

// Roles propios de una organización (docs/diseno/roles-propios.md): la pestaña «Roles propios» de la organización y, en los
// ajustes de acceso de un proyecto, ponerlos. Lo decide internal/accounts.

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		const b = "/orgs/{org}/roles"
		g.HandleFunc("GET "+b, s.acct(s.orgCustomRoles))
		g.HandleFunc("POST "+b, s.acct(s.orgCustomRoleAdd))
		g.HandleFunc("POST "+b+"/{id}/editar", s.acct(s.orgCustomRoleEdit))
		g.HandleFunc("POST "+b+"/{id}/borrar", s.acct(s.orgCustomRoleDelete))
		p.HandleFunc("POST /{org}/{proj}/ajustes/acceso/rol-propio", s.project(s.projAccessCustomRole))
	})
	vbase.AuditText(audit.OrgRoleCreated, textos.OrgEAudCreoRol)
	vbase.AuditText(audit.OrgRoleUpdated, textos.OrgEAudCambioRol)
	vbase.AuditText(audit.OrgRoleDeleted, textos.OrgEAudBorroRol)
}

// customPermLabel es lo que suma cada permiso, para una persona.
func customPermLabel(ctx context.Context, a authz.Action) string {
	if a == authz.ProjectWiki {
		return textos.OrgEEscribirWiki.T(ctx)
	}
	return authz.ActionLabelIn(ctx, a)
}

// customPerms son las casillas que se ofrecen con esa base (sin base, todas), marcadas las de on.
func customPerms(ctx context.Context, base authz.Role, on []string) []vbase.CustomPermOpt {
	var out []vbase.CustomPermOpt
	for _, a := range authz.CustomGrantable {
		if base != authz.RoleNone && !authz.AddsTo(base, a) {
			continue
		}
		out = append(out, vbase.CustomPermOpt{Action: string(a), Label: customPermLabel(ctx, a), Checked: slices.Contains(on, string(a))})
	}
	return out
}

func customRoleRows(ctx context.Context, rows []store.ListCustomRolesRow) []vbase.CustomRoleRow {
	var out []vbase.CustomRoleRow
	for _, r := range rows {
		base := authz.Role(r.BaseRole)
		out = append(out, vbase.CustomRoleRow{ID: r.ID.String(), Name: r.Name, Base: base, Perms: customPerms(ctx, base, r.Permissions), Holders: int(r.Holders)})
	}
	return out
}

func customRoleForm(r *http.Request) accounts.CustomRoleInput {
	in := accounts.CustomRoleInput{Name: formVal(r, "nombre"), Base: authz.Role(formVal(r, "base"))}
	for _, p := range r.PostForm["permiso"] {
		in.Permissions = append(in.Permissions, authz.Action(p))
	}
	return in
}

func (s *Server) orgCustomRoles(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	rows, err := s.accounts.ListCustomRoles(r.Context(), c, org)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.OrgESinRoles.T(r.Context()), textos.OrgENoCambioNada.T(r.Context()))
		return
	}
	vm := vcuentas.OrgRolesVM{OrgVM: s.orgBase(w, r, u, c, org, role, "roles", textos.OrgERolesPropios.T(r.Context())), Items: customRoleRows(r.Context(), rows), New: customPerms(r.Context(), authz.RoleNone, nil),
		CanEdit: s.authz.Can(r.Context(), c.Actor, authz.OrgRoles, authz.OrgRes(org.ID))}
	s.render(w, r, http.StatusOK, vcuentas.OrgRolesPage(vm))
}

// orgForRoles es la organización de la ruta para escribir: a quien no es de ella no se le dice que existe.
func (s *Server) orgForRoles(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, bool) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return org, false
	}
	return org, true
}

func (s *Server) orgCustomRoleAdd(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, ok := s.orgForRoles(w, r, c)
	if !ok {
		return
	}
	_, err := s.accounts.CreateCustomRole(r.Context(), c, org, customRoleForm(r))
	s.finish(w, r, "/orgs/"+org.Slug+"/roles", err, textos.OrgERolCreado.T(r.Context()))
}

func (s *Server) orgCustomRoleEdit(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, ok := s.orgForRoles(w, r, c)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	_, err = s.accounts.UpdateCustomRole(r.Context(), c, org, id, customRoleForm(r))
	s.finish(w, r, "/orgs/"+org.Slug+"/roles", err, textos.OrgERolGuardado.T(r.Context()))
}

func (s *Server) orgCustomRoleDelete(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, ok := s.orgForRoles(w, r, c)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/roles", s.accounts.DeleteCustomRole(r.Context(), c, org, id), textos.OrgERolBorrado.T(r.Context()))
}

// projCustomRoles añade a la pantalla de acceso los roles propios de la organización y cuál tiene cada acceso.
func (s *Server) projCustomRoles(r *http.Request, ref vbase.ProjectRef, vm *vbase.ProjectSettingsVM) error {
	ctx := r.Context()
	have, err := s.q.ListProjectCustomRoles(ctx, ref.Project.ID)
	if err != nil {
		return err
	}
	for _, h := range have {
		for i := range vm.Roles {
			if vm.Roles[i].ID == h.AccessID {
				vm.Roles[i].Custom = h.Name
			}
		}
	}
	if !vm.CanAccess {
		return nil
	}
	rows, err := s.q.ListCustomRoles(ctx, ref.Org.ID)
	vm.CustomRoles = customRoleRows(ctx, rows)
	return err
}

func (s *Server) projAccessCustomRole(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	to := ref.Base() + "/ajustes/acceso"
	bad := func(msg string) { s.finish(w, r, to, &accounts.Error{Kind: accounts.KindInvalid, Msg: msg}, "") }
	id, err := uuid.Parse(formVal(r, "rol_propio"))
	if err != nil {
		bad(textos.OrgEEligeRol.T(r.Context()))
		return
	}
	if v := formVal(r, "equipo"); v != "" {
		team, err := uuid.Parse(v)
		if err != nil {
			bad(textos.OrgEEligeEquipo.T(r.Context()))
			return
		}
		s.finish(w, r, to, s.accounts.AssignCustomRoleToTeam(r.Context(), c, ref.Project, team, id), textos.OrgEAccesoGuardado.T(r.Context()))
		return
	}
	handle := strings.TrimPrefix(formVal(r, "usuario"), "@")
	until, err := accounts.ParseAccessDate(formVal(r, "caduca"))
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	err = s.accounts.AssignCustomRoleToUser(r.Context(), c, ref.Project, handle, id, until)
	msg := textos.OrgEAccesoGuardado.T(r.Context())
	if err == nil {
		target, tErr := s.q.GetUserByHandle(r.Context(), handle)
		var to []uuid.UUID
		if tErr == nil {
			to = append(to, target.ID)
		}
		lc := s.taskLang(r.Context(), to)
		s.evAccess(r.Context(), *u, handle, ref.Org.ID, "proyecto:"+ref.Project.ID.String(), notify.Event{Href: ref.Base(),
			Title: textos.OrgETeDieronAcceso.T(lc, ui.FullName(ref.Org.Slug, ref.Project.Slug)), Body: textos.OrgETePusoRol.T(lc, u.Handle)})
		if tErr == nil {
			msg += s.tokensInherit(r.Context(), &ref.Project.ID, target.ID)
		}
	}
	s.finish(w, r, to, err, msg)
}
