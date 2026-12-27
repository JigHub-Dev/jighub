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
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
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
	vbase.AuditLabels[audit.ProjectAccessRequested] = textos.CuentasEmpresaAuditPidioAcceso.En(idioma.ES)
	vbase.AuditLabels[audit.ProjectAccessWithdrawn] = textos.CuentasEmpresaAuditRetiroPide.En(idioma.ES)
	vbase.AuditLabels[audit.ProjectAccessRejected] = textos.CuentasEmpresaAuditRechazoPide.En(idioma.ES)
}

func (s *Server) accessRequestsShow(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok {
		return
	}
	ctx := r.Context()
	res := authz.ProjectRes(ref.Project)
	vm := vcuentas.AccessRequestsVM{Ref: ref, Page: vbase.Page{Title: textos.CuentasEmpresaPedirTitulo.T(ctx, ref.Project.Name), User: u, Proj: &ref,
		Crumbs: []vbase.Crumb{{Label: ref.Project.Name, Href: ref.Base()}, {Label: textos.CuentasEmpresaPedirAcceso.T(ctx)}}}}
	vm.Page.FlashKind, vm.Page.Flash = s.avisoTake(w, r)
	vm.CanList = s.authz.Can(ctx, c.Actor, authz.ProjectSettings, res)
	vm.CanDecide = s.authz.Can(ctx, c.Actor, authz.ProjectAccess, res)
	var err error
	if vm.CanList {
		vm.Requests, err = s.accounts.AccessRequests(ctx, c, ref.Project)
		if err == nil {
			vm.Renews, err = s.accounts.AccessRenewals(ctx, c, ref.Project)
		}
	}
	if err == nil && u.Kind == "person" && !ref.Project.ArchivedAt.Valid {
		vm.Renew, vm.RenewUntil, _, err = s.accounts.RenewableAccess(ctx, ref.Project, u.ID)
	}
	if err == nil {
		vm.Mine, err = s.accounts.MyAccessRequest(ctx, c, ref.Project)
	}
	if err != nil {
		slog.Warn("cuentas: no se pudieron leer las peticiones de acceso", "proyecto", ref.Project.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaPedirNoLeidas.T(ctx), textos.CuentasEmpresaReintentaLuego.T(ctx))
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
	s.render(w, r, http.StatusOK, vcuentas.AccessRequestsPage(vm))
}

func (s *Server) accessRequestAsk(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.accounts.RequestProjectAccess(r.Context(), c, ref.Project, authz.Role(r.PostFormValue("rol")), r.PostFormValue("nota"))
	s.finish(w, r, ref.Base()+"/pedir-acceso", err, textos.CuentasEmpresaPedirPedido.T(r.Context()))
}

func (s *Server) accessRequestWithdraw(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok {
		return
	}
	s.finish(w, r, ref.Base()+"/pedir-acceso", s.accounts.WithdrawAccessRequest(r.Context(), c, ref.Project), textos.CuentasEmpresaPedirRetirada.T(r.Context()))
}

func (s *Server) accessRequestApprove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
	s.finish(w, r, ref.Base()+"/pedir-acceso", err, textos.CuentasEmpresaPedirDado.T(r.Context()))
}

func (s *Server) accessRequestReject(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
	s.finish(w, r, ref.Base()+"/pedir-acceso", err, textos.CuentasEmpresaPedirRechazada.T(r.Context()))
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
	ref := vbase.ProjectRef{Org: org, Project: p}
	dest := "proyecto-pide:" + p.ID.String() + ":" + by.String() + ":" + time.Now().UTC().Format("2006-01-02")
	// El aviso se guarda en la base: se escribe en español y se traducirá al pintarlo.
	stored := idioma.Con(ctx, string(idioma.ES))
	asks := textos.CuentasEmpresaAvisoPide
	if _, _, renewal, err := s.accounts.RenewableAccess(ctx, p, by); err == nil && renewal {
		asks = textos.CuentasEmpresaAvisoRenueva
	}
	for _, h := range handles {
		s.evAccess(ctx, who, h, p.OrgID, dest, notify.Event{Title: asks.T(stored, who.Handle, strings.TrimPrefix(ref.Base(), "/")),
			Href: ref.Base() + "/pedir-acceso", Body: textos.CuentasEmpresaAvisoPideNota.En(idioma.ES)})
	}
}

func (s *Server) noticeAccessAnswer(ctx context.Context, by store.User, ref vbase.ProjectRef, to store.User, request uuid.UUID, accept bool) {
	name := strings.TrimPrefix(ref.Base(), "/")
	stored := idioma.Con(ctx, string(idioma.ES)) // como en noticeAccessAsk
	title := textos.CuentasEmpresaAvisoNoAcepto.T(stored, name)
	if accept {
		title = textos.CuentasEmpresaAvisoYaTienes.T(stored, name)
	}
	s.evAccess(ctx, by, to.Handle, ref.Org.ID, "proyecto-respuesta:"+request.String(), notify.Event{Title: title, Href: ref.Base(),
		Body: textos.CuentasEmpresaAvisoContesto.T(stored, by.Handle)})
}
