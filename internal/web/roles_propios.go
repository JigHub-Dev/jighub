package web

// Roles propios de una organización (docs/diseno/roles-propios.md): la pestaña «Roles propios» de la organización y, en los
// ajustes de acceso de un proyecto, ponerlos. Lo decide internal/accounts.

import (
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web/ui"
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
	auditLabels[audit.OrgRoleCreated] = "Creó un rol propio"
	auditLabels[audit.OrgRoleUpdated] = "Cambió un rol propio"
	auditLabels[audit.OrgRoleDeleted] = "Borró un rol propio"
}

// customPermLabel es lo que suma cada permiso, para una persona.
func customPermLabel(a authz.Action) string {
	if a == authz.ProjectWiki {
		return "Escribir en la wiki"
	}
	return authz.ActionLabel(a)
}

// CustomPermOpt es una casilla de permiso.
type CustomPermOpt struct {
	Action, Label string
	Checked       bool
}

// CustomRoleRow es un rol propio en una pantalla.
type CustomRoleRow struct {
	ID, Name string
	Base     authz.Role
	Perms    []CustomPermOpt
	Holders  int
}

// Summary dice en una línea qué es el rol.
func (r CustomRoleRow) Summary() string {
	var on []string
	for _, p := range r.Perms {
		if p.Checked {
			on = append(on, p.Label)
		}
	}
	return r.Base.Label() + ", y además: " + strings.Join(on, "; ")
}

// OrgRolesVM es la pestaña «Roles propios» de la organización.
type OrgRolesVM struct {
	OrgVM
	Items   []CustomRoleRow
	New     []CustomPermOpt
	CanEdit bool
}

// customPerms son las casillas que se ofrecen con esa base (sin base, todas), marcadas las de on.
func customPerms(base authz.Role, on []string) []CustomPermOpt {
	var out []CustomPermOpt
	for _, a := range authz.CustomGrantable {
		if base != authz.RoleNone && !authz.AddsTo(base, a) {
			continue
		}
		out = append(out, CustomPermOpt{Action: string(a), Label: customPermLabel(a), Checked: slices.Contains(on, string(a))})
	}
	return out
}

func customRoleRows(rows []store.ListCustomRolesRow) []CustomRoleRow {
	var out []CustomRoleRow
	for _, r := range rows {
		base := authz.Role(r.BaseRole)
		out = append(out, CustomRoleRow{ID: r.ID.String(), Name: r.Name, Base: base, Perms: customPerms(base, r.Permissions), Holders: int(r.Holders)})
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los roles", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	vm := OrgRolesVM{OrgVM: s.orgBase(w, r, u, c, org, role, "roles", "Roles propios"), Items: customRoleRows(rows), New: customPerms(authz.RoleNone, nil),
		CanEdit: s.authz.Can(r.Context(), c.Actor, authz.OrgRoles, authz.OrgRes(org.ID))}
	s.render(w, r, http.StatusOK, orgRolesPage(vm))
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
	s.finish(w, r, "/orgs/"+org.Slug+"/roles", err, "Rol creado. Se pone desde los ajustes de acceso de cada proyecto.")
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
	s.finish(w, r, "/orgs/"+org.Slug+"/roles", err, "Rol guardado.")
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
	s.finish(w, r, "/orgs/"+org.Slug+"/roles", s.accounts.DeleteCustomRole(r.Context(), c, org, id), "Rol borrado. Quien lo tenía queda con la base.")
}

// projCustomRoles añade a la pantalla de acceso los roles propios de la organización y cuál tiene cada acceso.
func (s *Server) projCustomRoles(r *http.Request, ref ProjectRef, vm *ProjectSettingsVM) error {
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
	vm.CustomRoles = customRoleRows(rows)
	return err
}

func (s *Server) projAccessCustomRole(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	to := ref.Base() + "/ajustes/acceso"
	bad := func(msg string) { s.finish(w, r, to, &accounts.Error{Kind: accounts.KindInvalid, Msg: msg}, "") }
	id, err := uuid.Parse(formVal(r, "rol_propio"))
	if err != nil {
		bad("Elige un rol propio.")
		return
	}
	if v := formVal(r, "equipo"); v != "" {
		team, err := uuid.Parse(v)
		if err != nil {
			bad("Elige un equipo.")
			return
		}
		s.finish(w, r, to, s.accounts.AssignCustomRoleToTeam(r.Context(), c, ref.Project, team, id), "Acceso guardado.")
		return
	}
	handle := strings.TrimPrefix(formVal(r, "usuario"), "@")
	until, err := accounts.ParseAccessDate(formVal(r, "caduca"))
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	err = s.accounts.AssignCustomRoleToUser(r.Context(), c, ref.Project, handle, id, until)
	msg := "Acceso guardado."
	if err == nil {
		s.evAccess(r.Context(), *u, handle, ref.Org.ID, "proyecto:"+ref.Project.ID.String(), notify.Event{Href: ref.Base(),
			Title: "Te dieron acceso a " + ui.FullName(ref.Org.Slug, ref.Project.Slug), Body: "@" + u.Handle + " te puso un rol propio."})
		if target, tErr := s.q.GetUserByHandle(r.Context(), handle); tErr == nil {
			msg += s.tokensInherit(r.Context(), &ref.Project.ID, target.ID)
		}
	}
	s.finish(w, r, to, err, msg)
}
