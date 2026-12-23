package web

// Pedir acceso a un proyecto (internal/accounts/accesos_peticiones.go).

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		s.accounts.OnAccessAsked = s.noticeAccessAsk
		p.HandleFunc("GET /{org}/{proj}/pedir-acceso", s.project(s.accessRequestsShow))
		p.HandleFunc("POST /{org}/{proj}/pedir-acceso", s.project(s.accessRequestAsk))
		p.HandleFunc("POST /{org}/{proj}/pedir-acceso/retirar", s.project(s.accessRequestWithdraw))
		p.HandleFunc("POST /{org}/{proj}/pedir-acceso/{id}/aceptar", s.project(s.accessRequestApprove))
		p.HandleFunc("POST /{org}/{proj}/pedir-acceso/{id}/rechazar", s.project(s.accessRequestReject))
	})
	auditLabels[audit.ProjectAccessRequested] = "Pidió acceso a un proyecto"
	auditLabels[audit.ProjectAccessWithdrawn] = "Retiró su petición de acceso"
	auditLabels[audit.ProjectAccessRejected] = "Rechazó una petición de acceso"
}

// AccessRequestsVM es la página de pedir acceso: a quien mantiene, la lista; a los demás, el formulario o lo que ya pidió.
type AccessRequestsVM struct {
	Page      Page
	Ref       ProjectRef
	CanList   bool
	CanDecide bool
	Requests  []store.ListAccessRequestsRow
	Mine      *store.GetPendingAccessRequestRow
	Askable   []authz.Role // los roles por encima del que ya se tiene
}

func (s *Server) accessRequestsShow(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok {
		return
	}
	ctx := r.Context()
	res := authz.ProjectRes(ref.Project)
	vm := AccessRequestsVM{Ref: ref, Page: Page{Title: "Pedir acceso · " + ref.Project.Name, User: u, Proj: &ref,
		Crumbs: []Crumb{{Label: ref.Project.Name, Href: ref.Base()}, {Label: "Acceso"}}}}
	vm.Page.FlashKind, vm.Page.Flash = s.avisoTake(w, r)
	vm.CanList = s.authz.Can(ctx, c.Actor, authz.ProjectSettings, res)
	vm.CanDecide = s.authz.Can(ctx, c.Actor, authz.ProjectAccess, res)
	var err error
	if vm.CanList {
		vm.Requests, err = s.accounts.AccessRequests(ctx, c, ref.Project)
	}
	if err == nil {
		vm.Mine, err = s.accounts.MyAccessRequest(ctx, c, ref.Project)
	}
	if err != nil {
		slog.Warn("cuentas: no se pudieron leer las peticiones de acceso", "proyecto", ref.Project.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No se pudieron leer las peticiones", "Vuelve a intentarlo en un momento.")
		return
	}
	if have, err := s.authz.ProjectRole(ctx, c.Actor, res); err == nil && u.Kind == "person" && !ref.Project.ArchivedAt.Valid {
		for _, role := range []authz.Role{authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer} {
			if !have.AtLeast(role) {
				vm.Askable = append(vm.Askable, role)
			}
		}
	}
	noStore(w)
	s.render(w, r, http.StatusOK, accessRequestsPage(vm))
}

func (s *Server) accessRequestAsk(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.accounts.RequestProjectAccess(r.Context(), c, ref.Project, authz.Role(r.PostFormValue("rol")), r.PostFormValue("nota"))
	s.finish(w, r, ref.Base()+"/pedir-acceso", err, "Pediste acceso. Te avisaremos cuando contesten.")
}

func (s *Server) accessRequestWithdraw(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok {
		return
	}
	s.finish(w, r, ref.Base()+"/pedir-acceso", s.accounts.WithdrawAccessRequest(r.Context(), c, ref.Project), "Petición retirada.")
}

func (s *Server) accessRequestApprove(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	until, err := accounts.ParseAccessDate(r.PostFormValue("caduca"))
	if err == nil {
		var to store.User
		to, err = s.accounts.ApproveAccessRequest(r.Context(), c, ref.Project, id, authz.Role(r.PostFormValue("rol")), until)
		if err == nil {
			s.noticeAccessAnswer(r.Context(), *u, ref, to, id, true)
		}
	}
	s.finish(w, r, ref.Base()+"/pedir-acceso", err, "Acceso dado.")
}

func (s *Server) accessRequestReject(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	to, err := s.accounts.RejectAccessRequest(r.Context(), c, ref.Project, id)
	if err == nil {
		s.noticeAccessAnswer(r.Context(), *u, ref, to, id, false)
	}
	s.finish(w, r, ref.Base()+"/pedir-acceso", err, "Petición rechazada.")
}

// noticeAccessAsk avisa a quien puede contestar. La clave lleva el día: retirar y volver a pedir no repite el aviso.
func (s *Server) noticeAccessAsk(ctx context.Context, p store.Project, by uuid.UUID) {
	who, err := s.q.GetUser(ctx, by)
	if err != nil {
		slog.Warn("cuentas: no se pudo avisar de una petición de acceso", "proyecto", p.Slug, "error", err)
		return
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		slog.Warn("cuentas: no se pudo avisar de una petición de acceso", "proyecto", p.Slug, "error", err)
		return
	}
	handles, err := s.accounts.AccessRequestDeciders(ctx, p)
	if err != nil {
		slog.Warn("cuentas: no se pudo saber a quién avisar de una petición de acceso", "proyecto", p.Slug, "error", err)
		return
	}
	ref := ProjectRef{Org: org, Project: p}
	dest := "proyecto-pide:" + p.ID.String() + ":" + by.String() + ":" + time.Now().UTC().Format("2006-01-02")
	for _, h := range handles {
		s.evAccess(ctx, who, h, p.OrgID, dest, notify.Event{Title: "@" + who.Handle + " pide acceso a " + strings.TrimPrefix(ref.Base(), "/"),
			Href: ref.Base() + "/pedir-acceso", Body: "Se acepta o se rechaza ahí."})
	}
}

func (s *Server) noticeAccessAnswer(ctx context.Context, by store.User, ref ProjectRef, to store.User, request uuid.UUID, accept bool) {
	name := strings.TrimPrefix(ref.Base(), "/")
	title := "No aceptaron tu petición de acceso a " + name
	if accept {
		title = "Ya tienes acceso a " + name
	}
	s.evAccess(ctx, by, to.Handle, ref.Org.ID, "proyecto-respuesta:"+request.String(), notify.Event{Title: title, Href: ref.Base(),
		Body: "Lo contestó @" + by.Handle + "."})
}
