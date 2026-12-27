package web

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// Plan y facturación: /orgs/{org}/facturacion. Los mantenedores la ven. Con un proveedor que cobre, los dueños la gestionan; sin
// él, el plan lo asigna la administración desde /admin/organizaciones/{org}.
func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/facturacion", s.acct(s.billingView))
		g.HandleFunc("POST /orgs/{org}/facturacion/plan", s.acct(s.billingPlan))
		g.HandleFunc("POST /orgs/{org}/facturacion/cancelar", s.acct(s.billingCancel))
		g.HandleFunc("POST /orgs/{org}/facturacion/reanudar", s.acct(s.billingResume))
		g.HandleFunc("POST /orgs/{org}/facturacion/metodo", s.acct(s.billingMethod))
		g.HandleFunc("GET /orgs/{org}/facturacion/facturas/{number}", s.acct(s.billingInvoice))
		g.HandleFunc("GET /orgs/{org}/facturacion/facturas/{number}/descarga", s.acct(s.billingInvoiceDownload))
		g.HandleFunc("GET /orgs/{org}/facturacion/limites", s.acct(s.limitsView))
		g.HandleFunc("POST /orgs/{org}/facturacion/limites", s.acct(s.limitsSet))
		g.HandleFunc("POST /orgs/{org}/facturacion/limites/quitar", s.acct(s.limitsClear))
		g.HandleFunc("POST /admin/organizaciones/{org}/plan", s.adminOnly(s.adminSetPlan))
	})
	for k, v := range billingAuditLabels {
		vbase.AuditText(k, v)
	}
}

var billingAuditLabels = map[string]idioma.Texto{
	"billing.plan.changed": textos.ComunidadPortalFacturacionAuditPlan, "billing.cancelled": textos.ComunidadPortalFacturacionAuditCancelada, "billing.resumed": textos.ComunidadPortalFacturacionAuditMantenida,
	"billing.payment_method.set": textos.ComunidadPortalFacturacionAuditMetodo, "billing.invoice.issued": textos.ComunidadPortalFacturacionAuditFactura,
	"billing.renewed": textos.ComunidadPortalFacturacionAuditPeriodo, "quota.override.set": textos.ComunidadPortalFacturacionAuditLimite, "quota.override.cleared": textos.ComunidadPortalFacturacionAuditLimiteQuitado,
	"quota.exceeded": textos.ComunidadPortalFacturacionAuditCuota,
}

func (s *Server) billingBack(org store.Organization) string {
	return "/orgs/" + org.Slug + "/facturacion"
}

func (s *Server) billingView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	ov, err := s.billing.View(r.Context(), c, org)
	if err != nil {
		if accounts.KindOf(err) == accounts.KindForbidden {
			s.fail(w, r, http.StatusForbidden, textos.ComunidadPortalFacturacionLoVen.T(r.Context()), textos.ComunidadPortalFacturacionPideRol.T(r.Context()))
			return
		}
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadPortalFacturacionNoPlan.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	vm := vcuentas.BillingVM{OrgVM: s.orgBase(w, r, u, c, org, role, "facturacion", textos.ComunidadPortalFacturacionTitulo.T(r.Context())), Ov: ov, Admin: c.Actor.Admin && ov.Enabled, LimitOf: s.quota.LimitOf}
	vm.CanBilling = true
	vm.Fill()
	s.render(w, r, http.StatusOK, vcuentas.BillingPage(vm))
}

// billingDo corre una operación de facturación de un dueño y vuelve a la pantalla con el aviso.
func (s *Server) billingDo(w http.ResponseWriter, r *http.Request, c accounts.Caller, do func(org store.Organization) (string, error)) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	msg, err := do(org)
	s.finish(w, r, s.billingBack(org), err, msg)
}

func (s *Server) billingPlan(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.billingDo(w, r, c, func(org store.Organization) (string, error) {
		key := formVal(r, "plan")
		inv, err := s.billing.ChangePlan(r.Context(), c, org, key)
		if err != nil {
			return "", err
		}
		plan, _ := s.q.GetPlan(r.Context(), key)
		if inv == nil {
			return textos.ComunidadPortalFacturacionPrueba.T(r.Context(), textos.PlanNombre(r.Context(), plan.Key, plan.Name), int(plan.TrialDays), textos.CuentasDatosModoPrueba.T(r.Context())), nil
		}
		return textos.ComunidadPortalFacturacionCambiado.T(r.Context(), textos.PlanNombre(r.Context(), plan.Key, plan.Name), inv.Number, textos.CuentasDatosModoPrueba.T(r.Context())), nil
	})
}

func (s *Server) billingCancel(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.billingDo(w, r, c, func(org store.Organization) (string, error) {
		return textos.ComunidadPortalFacturacionCancelada.T(r.Context()), s.billing.Cancel(r.Context(), c, org)
	})
}

func (s *Server) billingResume(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.billingDo(w, r, c, func(org store.Organization) (string, error) {
		return textos.ComunidadPortalFacturacionSigue.T(r.Context()), s.billing.Resume(r.Context(), c, org)
	})
}

func (s *Server) billingMethod(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.billingDo(w, r, c, func(org store.Organization) (string, error) {
		return textos.ComunidadPortalFacturacionMetodoGuardado.T(r.Context()), s.billing.SetPaymentMethod(r.Context(), c, org, formVal(r, "metodo"))
	})
}

func (s *Server) invoiceOf(w http.ResponseWriter, r *http.Request, c accounts.Caller) (vcuentas.InvoiceVM, bool) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return vcuentas.InvoiceVM{}, false
	}
	inv, err := s.billing.Invoice(r.Context(), c, org, r.PathValue("number"))
	if err != nil {
		if k := accounts.KindOf(err); k == accounts.KindNotFound || k == accounts.KindForbidden {
			s.notFound(w, r)
		} else {
			s.fail(w, r, http.StatusInternalServerError, textos.ComunidadPortalFacturacionNoFactura.T(r.Context()), idioma.Mensaje(r.Context(), err))
		}
		return vcuentas.InvoiceVM{}, false
	}
	return newInvoiceVM(r.Context(), org, role, inv, s.billing.Provider().Name()), true
}

func (s *Server) billingInvoice(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, ok := s.invoiceOf(w, r, c)
	if !ok {
		return
	}
	org := vm.Org
	vm.Page = s.pageFor(w, r, u, textos.ComunidadPortalFacturacionFacturaTitulo.T(r.Context(), vm.Number, org.Name), "orgs", vbase.Crumb{Label: textos.ComunOrganizaciones.T(r.Context()), Href: "/orgs"}, vbase.Crumb{Label: org.Name, Href: "/orgs/" + org.Slug},
		vbase.Crumb{Label: textos.ComunidadPortalFacturacionTitulo.T(r.Context()), Href: s.billingBack(org)}, vbase.Crumb{Label: vm.Number})
	s.render(w, r, http.StatusOK, vcuentas.InvoicePage(vm))
}

func (s *Server) billingInvoiceDownload(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, ok := s.invoiceOf(w, r, c)
	if !ok {
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="factura-`+vm.Number+`.html"`)
	s.render(w, r, http.StatusOK, vcuentas.InvoiceDocument(vm))
}

// ---- plan puesto por la administración ----

func (s *Server) adminSetPlan(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	plan, err := s.billing.AdminSetPlan(r.Context(), c, org, formVal(r, "plan"))
	s.finish(w, r, "/admin/organizaciones/"+org.Slug, err, textos.ComunidadPortalFacturacionEnPlan.T(r.Context(), org.Name, textos.PlanNombre(r.Context(), plan.Key, plan.Name)))
}

// ---- límites a mano (solo el administrador de la instalación) ----

func (s *Server) limitsView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	if !c.Actor.Admin || !s.billing.Enabled() {
		s.notFound(w, r)
		return
	}
	ov, err := s.billing.View(r.Context(), c, org)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadPortalFacturacionNoPlan.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	ovs, err := s.billing.Overrides(r.Context(), c, org)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadPortalFacturacionNoLimites.T(r.Context()), idioma.Mensaje(r.Context(), err))
		return
	}
	vm := vcuentas.LimitsVM{OrgVM: s.orgBase(w, r, u, c, org, role, "facturacion", textos.ComunidadPortalFacturacionLimitesMano.T(r.Context())), Plan: textos.PlanNombre(r.Context(), ov.Summary.Plan.Key, ov.Summary.Plan.Name)}
	vm.CanBilling = true
	manual := map[quota.Resource]store.OrgQuotaOverride{}
	for _, o := range ovs {
		manual[quota.Resource(o.Resource)] = o
	}
	for _, ln := range ov.Summary.Lines {
		row := vcuentas.QuotaLimitRow{Key: string(ln.Resource), Label: vcuentas.Capital(ln.Resource.LabelIn(r.Context())), Unit: ln.Resource.UnitIn(r.Context()), Effective: vcuentas.LimitTextIn(r.Context(), ln.Limit, ln.Resource)}
		if pl := s.quota.LimitOf(ov.Summary.Plan, ln.Resource); true {
			row.PlanText = vcuentas.LimitTextIn(r.Context(), pl, ln.Resource)
		}
		if o, set := manual[ln.Resource]; set {
			row.Manual, row.Note = true, o.Note
			if o.LimitValue != nil {
				row.Value = strconv.Itoa(int(*o.LimitValue))
			}
			row.Unlimited = o.LimitValue == nil
		}
		vm.Rows = append(vm.Rows, row)
	}
	s.render(w, r, http.StatusOK, vcuentas.LimitsPage(vm))
}

func (s *Server) limitsSet(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	if !s.billing.Enabled() { // sin planes no hay pantalla de límites (limitsView)
		s.notFound(w, r)
		return
	}
	back := s.billingBack(org) + "/limites"
	var value *int
	if r.PostFormValue("ilimitado") == "" {
		n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("valor")))
		if err != nil || n < 0 {
			s.finish(w, r, back, &accounts.Error{Kind: accounts.KindInvalid, Msg: textos.ComunidadPortalFacturacionNumero.T(r.Context())}, "")
			return
		}
		value = &n
	}
	err := s.billing.SetOverride(r.Context(), c, org, quota.Resource(formVal(r, "recurso")), value, formVal(r, "nota"))
	s.finish(w, r, back, err, textos.ComunidadPortalFacturacionFijado.T(r.Context()))
}

func (s *Server) limitsClear(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	if !s.billing.Enabled() { // sin planes no hay pantalla de límites (limitsView)
		s.notFound(w, r)
		return
	}
	err := s.billing.ClearOverride(r.Context(), c, org, quota.Resource(formVal(r, "recurso")))
	s.finish(w, r, s.billingBack(org)+"/limites", err, textos.ComunidadPortalFacturacionVuelve.T(r.Context()))
}
