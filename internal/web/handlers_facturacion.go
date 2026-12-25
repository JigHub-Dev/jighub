package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/billing"
	"jighub/internal/quota"
	"jighub/internal/store"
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
		vbase.AuditLabels[k] = v
	}
}

var billingAuditLabels = map[string]string{
	"billing.plan.changed": "Cambió de plan", "billing.cancelled": "Canceló la suscripción", "billing.resumed": "Mantuvo la suscripción",
	"billing.payment_method.set": "Eligió el método de pago de prueba", "billing.invoice.issued": "Se emitió una factura de prueba",
	"billing.renewed": "Se cerró un periodo de la suscripción", "quota.override.set": "Fijó un límite a mano", "quota.override.cleared": "Quitó un límite fijado a mano",
	"quota.exceeded": "Cuota del plan agotada",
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
			s.fail(w, r, http.StatusForbidden, "El plan lo ven los mantenedores y dueños", "Pide a un dueño de la organización que te dé el rol de mantenedor.")
			return
		}
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el plan", err.Error())
		return
	}
	vm := vcuentas.BillingVM{OrgVM: s.orgBase(w, r, u, c, org, role, "facturacion", "Plan y facturación"), Ov: ov, Admin: c.Actor.Admin && ov.Enabled, LimitOf: s.quota.LimitOf}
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
			return fmt.Sprintf("Empezó la prueba gratis del plan %s (%d días). %s", plan.Name, plan.TrialDays, billing.TestModeNotice), nil
		}
		return fmt.Sprintf("Ahora estás en el plan %s. Factura %s emitida. %s", plan.Name, inv.Number, billing.TestModeNotice), nil
	})
}

func (s *Server) billingCancel(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.billingDo(w, r, c, func(org store.Organization) (string, error) {
		return "Suscripción cancelada: el plan sigue hasta el final del periodo y después pasas a Gratis.", s.billing.Cancel(r.Context(), c, org)
	})
}

func (s *Server) billingResume(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.billingDo(w, r, c, func(org store.Organization) (string, error) {
		return "La suscripción sigue: se renovará al final del periodo.", s.billing.Resume(r.Context(), c, org)
	})
}

func (s *Server) billingMethod(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.billingDo(w, r, c, func(org store.Organization) (string, error) {
		return "Método de pago de prueba guardado.", s.billing.SetPaymentMethod(r.Context(), c, org, formVal(r, "metodo"))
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
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la factura", err.Error())
		}
		return vcuentas.InvoiceVM{}, false
	}
	return newInvoiceVM(org, role, inv, s.billing.Provider().Name()), true
}

func (s *Server) billingInvoice(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, ok := s.invoiceOf(w, r, c)
	if !ok {
		return
	}
	org := vm.Org
	vm.Page = s.pageFor(w, r, u, "Factura "+vm.Number+" · "+org.Name, "orgs", vbase.Crumb{Label: "Organizaciones", Href: "/orgs"}, vbase.Crumb{Label: org.Name, Href: "/orgs/" + org.Slug},
		vbase.Crumb{Label: "Plan y facturación", Href: s.billingBack(org)}, vbase.Crumb{Label: vm.Number})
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
	s.finish(w, r, "/admin/organizaciones/"+org.Slug, err, org.Name+" está ahora en el plan "+plan.Name+".")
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el plan", err.Error())
		return
	}
	ovs, err := s.billing.Overrides(r.Context(), c, org)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los límites", err.Error())
		return
	}
	vm := vcuentas.LimitsVM{OrgVM: s.orgBase(w, r, u, c, org, role, "facturacion", "Límites a mano"), Plan: ov.Summary.Plan.Name}
	vm.CanBilling = true
	manual := map[quota.Resource]store.OrgQuotaOverride{}
	for _, o := range ovs {
		manual[quota.Resource(o.Resource)] = o
	}
	for _, ln := range ov.Summary.Lines {
		row := vcuentas.QuotaLimitRow{Key: string(ln.Resource), Label: vcuentas.Capital(ln.Resource.Label()), Unit: ln.Resource.Unit(), Effective: vcuentas.LimitText(ln.Limit, ln.Resource)}
		if pl := s.quota.LimitOf(ov.Summary.Plan, ln.Resource); true {
			row.PlanText = vcuentas.LimitText(pl, ln.Resource)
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
			s.finish(w, r, back, &accounts.Error{Kind: accounts.KindInvalid, Msg: "Escribe un número entero de 0 en adelante, o marca «Ilimitado»."}, "")
			return
		}
		value = &n
	}
	err := s.billing.SetOverride(r.Context(), c, org, quota.Resource(formVal(r, "recurso")), value, formVal(r, "nota"))
	s.finish(w, r, back, err, "Límite fijado a mano.")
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
	s.finish(w, r, s.billingBack(org)+"/limites", err, "Volvió a valer el límite del plan.")
}
