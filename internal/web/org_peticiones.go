package web

// Pedir entrar en una organización (internal/accounts/org_peticiones.go). La misma página sirve a quien pide y a quien decide.

import (
	"context"
	"log/slog"
	"net/http"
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
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		s.accounts.OnOrgAccessAsked = s.noticeOrgJoinAsk
		g.HandleFunc("GET /orgs/{org}/pedir-entrar", s.acct(s.orgJoinShow))
		g.HandleFunc("POST /orgs/{org}/pedir-entrar", s.acct(s.orgJoinAsk))
		g.HandleFunc("POST /orgs/{org}/pedir-entrar/retirar", s.acct(s.orgJoinWithdraw))
		g.HandleFunc("POST /orgs/{org}/pedir-entrar/{id}/aceptar", s.acct(s.orgJoinApprove))
		g.HandleFunc("POST /orgs/{org}/pedir-entrar/{id}/rechazar", s.acct(s.orgJoinReject))
	})
	vbase.AuditLabels[audit.OrgAccessRequested] = textos.CuentasEmpresaAuditPidioEntrar.En(idioma.ES)
	vbase.AuditLabels[audit.OrgAccessWithdrawn] = textos.CuentasEmpresaAuditRetiroEntrar.En(idioma.ES)
	vbase.AuditLabels[audit.OrgAccessRejected] = textos.CuentasEmpresaAuditRechazoEntrar.En(idioma.ES)
}

// orgJoinOrg es la organización si quien mira la ve; si no, contesta como si no existiera.
func (s *Server) orgJoinOrg(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, bool) {
	org, err := s.accounts.OrgForAccessRequest(r.Context(), c, r.PathValue("org"))
	switch {
	case accounts.KindOf(err) == accounts.KindNotFound:
		s.notFound(w, r)
	case err != nil:
		slog.Warn("cuentas: no se pudo abrir la petición para entrar", "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaEntrarNoAbierta.T(r.Context()), textos.CuentasEmpresaReintentaLuego.T(r.Context()))
	default:
		return org, true
	}
	return org, false
}

func (s *Server) orgJoinShow(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.orgJoinOrg(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	vm := vcuentas.OrgJoinVM{Org: org, Page: s.pageFor(w, r, u, textos.CuentasEmpresaEntrarEn.T(ctx, org.Name), "", vbase.Crumb{Label: org.Name, Href: "/" + org.Slug}, vbase.Crumb{Label: textos.CuentasEmpresaEntrarMiga.T(ctx)})}
	vm.CanDecide = s.authz.Can(ctx, c.Actor, authz.OrgMembersManage, authz.OrgRes(org.ID))
	if _, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID}); err == nil {
		vm.Member = true
	}
	var err error
	if vm.CanDecide {
		vm.Requests, err = s.accounts.OrgAccessRequests(ctx, c, org)
	}
	if err == nil && !vm.Member {
		vm.Mine, err = s.accounts.MyOrgAccessRequest(ctx, c, org)
	}
	if err != nil {
		slog.Warn("cuentas: no se pudieron leer las peticiones para entrar", "org", org.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaPedirNoLeidas.T(ctx), textos.CuentasEmpresaReintentaLuego.T(ctx))
		return
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.OrgJoinPage(vm))
}

func (s *Server) orgJoinAsk(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, ok := s.orgJoinOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.accounts.RequestOrgAccess(r.Context(), c, org.Slug, r.PostFormValue("nota"))
	s.finish(w, r, vcuentas.OrgJoinPath(org), err, textos.CuentasEmpresaEntrarPedido.T(r.Context()))
}

func (s *Server) orgJoinWithdraw(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, ok := s.orgJoinOrg(w, r, c)
	if !ok {
		return
	}
	s.finish(w, r, vcuentas.OrgJoinPath(org), s.accounts.WithdrawOrgAccessRequest(r.Context(), c, org.Slug), textos.CuentasEmpresaPedirRetirada.T(r.Context()))
}

func (s *Server) orgJoinApprove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.orgJoinOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	to, err := s.accounts.ApproveOrgAccessRequest(r.Context(), c, org, id, authz.Role(r.PostFormValue("rol")))
	if err == nil {
		s.noticeOrgJoinAnswer(r.Context(), u, org, to, id, true)
	}
	s.finish(w, r, vcuentas.OrgJoinPath(org), err, textos.CuentasEmpresaEntrarYaEs.T(r.Context()))
}

func (s *Server) orgJoinReject(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.orgJoinOrg(w, r, c)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	to, err := s.accounts.RejectOrgAccessRequest(r.Context(), c, org, id)
	if err == nil {
		s.noticeOrgJoinAnswer(r.Context(), u, org, to, id, false)
	}
	s.finish(w, r, vcuentas.OrgJoinPath(org), err, textos.CuentasEmpresaPedirRechazada.T(r.Context()))
}

// noticeOrgJoinAsk avisa a los dueños. La clave lleva el día: retirar y volver a pedir no repite el aviso.
func (s *Server) noticeOrgJoinAsk(ctx context.Context, org store.Organization, by uuid.UUID) {
	who, err := s.q.GetUser(ctx, by)
	if err != nil {
		slog.Warn("cuentas: no se pudo avisar de una petición para entrar", "org", org.Slug, "error", err)
		return
	}
	handles, err := s.accounts.OrgAccessRequestDeciders(ctx, org)
	if err != nil {
		slog.Warn("cuentas: no se pudo saber a quién avisar de una petición para entrar", "org", org.Slug, "error", err)
		return
	}
	// El aviso se guarda en la base: se escribe en español y se traducirá al pintarlo.
	stored := idioma.Con(ctx, string(idioma.ES))
	dest := "org-pide:" + org.ID.String() + ":" + by.String() + ":" + time.Now().UTC().Format("2006-01-02")
	for _, h := range handles {
		s.evAccess(ctx, who, h, org.ID, dest, notify.Event{Title: textos.CuentasEmpresaEntrarAvisoPide.T(stored, who.Handle, org.Name),
			Href: vcuentas.OrgJoinPath(org), Body: textos.CuentasEmpresaAvisoPideNota.En(idioma.ES)})
	}
}

func (s *Server) noticeOrgJoinAnswer(ctx context.Context, by store.User, org store.Organization, to store.User, request uuid.UUID, accept bool) {
	stored := idioma.Con(ctx, string(idioma.ES)) // como en noticeOrgJoinAsk
	title := textos.CuentasEmpresaEntrarAvisoNo.T(stored, org.Name)
	if accept {
		title = textos.CuentasEmpresaEntrarAvisoYa.T(stored, org.Name)
	}
	s.evAccess(ctx, by, to.Handle, org.ID, "org-respuesta:"+request.String(), notify.Event{Title: title, Href: "/" + org.Slug,
		Body: textos.CuentasEmpresaAvisoContesto.T(stored, by.Handle)})
}
