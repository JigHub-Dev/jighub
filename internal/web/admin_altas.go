package web

// «Altas» en la administración (/admin/altas): quién puede crear una cuenta hoy y cerrarlo más sin redesplegar. Desde aquí
// solo se cierra; abrir se hace en la configuración del servidor (accounts.SetSignupRules).

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+vbase.SignupAdminPath, s.adminOnly(s.adminSignupRules))
		g.HandleFunc("POST "+vbase.SignupAdminPath, s.adminOnly(s.fresh(s.adminSetSignupRules)))
		s.api.SetRegistrationStatus(s.registrationStatus)
	})
	vbase.AuditText(audit.SignupRulesChanged, textos.OrgAWhoCanSignUp)
	vbase.AuditText(audit.InstanceCaps, textos.OrgACapsChanged)
}

// signupPolicy es el modo de registro que rige ahora: JIGHUB_SIGNUP o el más cerrado que haya puesto la administración. Si no
// se puede leer, cerrado.
func (s *Server) signupPolicy(ctx context.Context) string {
	r, err := accounts.ReadSignupRules(ctx, s.q)
	if err != nil {
		slog.ErrorContext(ctx, "altas: no se pudo leer el cierre; se toma como cerrado", "error", err)
		return auth.SignupClosed
	}
	return accounts.StricterPolicy(s.cfg.Signup, r.Policy)
}

// registrationStatus es lo que enseña la API (quién puede lo decide ella).
func (s *Server) registrationStatus(ctx context.Context) (api.RegistrationStatus, error) {
	rules, err := accounts.ReadSignupRules(ctx, s.q)
	if err != nil {
		return api.RegistrationStatus{}, err
	}
	people, err := s.q.CountPeople(ctx)
	if err != nil {
		return api.RegistrationStatus{}, err
	}
	day, err := s.q.CountSignupsSince(ctx, pgtype.Timestamptz{Time: time.Now().Add(-24 * time.Hour), Valid: true})
	if err != nil {
		return api.RegistrationStatus{}, err
	}
	list := func(v []string) []string { return append([]string{}, v...) } // nunca null
	return api.RegistrationStatus{Effective: accounts.StricterPolicy(s.cfg.Signup, rules.Policy), Configured: s.cfg.Signup, ClosedByAdmin: rules.Policy,
		ConfigDomains: list(s.cfg.SignupDomains), ConfigBlocked: list(s.cfg.SignupBlockedDomains),
		AdminDomains: list(rules.Domains), AdminBlocked: list(rules.Blocked),
		Accounts: int(people), MaxAccounts: s.cfg.MaxAccounts, SignupsLastDay: int(day), SignupsPerDay: s.cfg.SignupsPerDay}, nil
}

// signupPolicies son las opciones que cierran más que la configuración, además de dejarla como está.
func signupPolicies(ctx context.Context, configured string) []vbase.AuditOption {
	out := []vbase.AuditOption{{Value: "", Label: textos.OrgAAsConfigured.T(ctx, configured)}}
	if configured == auth.SignupOpen {
		out = append(out, vbase.AuditOption{Value: auth.SignupInvite, Label: textos.OrgAInviteOnly.T(ctx)})
	}
	if configured != auth.SignupClosed {
		out = append(out, vbase.AuditOption{Value: auth.SignupClosed, Label: textos.ComunCerrado.T(ctx)})
	}
	return out
}

func (s *Server) signupAdminVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (vadmin.AdminSignupVM, bool) {
	ov, err := s.accounts.AdminOverview(r.Context(), c) // rechaza a quien no administra
	if err != nil {
		s.adminFail(w, r, err)
		return vadmin.AdminSignupVM{}, false
	}
	rules, err := accounts.ReadSignupRules(r.Context(), s.q)
	if err != nil {
		s.adminFail(w, r, err)
		return vadmin.AdminSignupVM{}, false
	}
	return vadmin.AdminSignupVM{Page: s.adminPage(w, r, u, textos.OrgASignups.T(r.Context()), textos.OrgASignups.T(r.Context())),
		Effective: adminSignup(r.Context(), accounts.StricterPolicy(s.cfg.Signup, rules.Policy)), Configured: s.cfg.Signup,
		Policy: rules.Policy, Policies: signupPolicies(r.Context(), s.cfg.Signup),
		Domains: strings.Join(rules.Domains, "\n"), Blocked: strings.Join(rules.Blocked, "\n"),
		ConfDoms: s.cfg.SignupDomains, ConfBlock: s.cfg.SignupBlockedDomains,
		Places: vadmin.AdminRoom(r.Context(), ov.Places, ov.PlacesMax), Today: vbase.ItoaN(ov.Signups24h) + " · " + vadmin.AdminRoom(r.Context(), ov.Signups24h, ov.SignupsMax)}, true
}

func (s *Server) adminSignupRules(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm, ok := s.signupAdminVM(w, r, u, c)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, vadmin.AdminSignupPage(vm))
}

func (s *Server) adminSetSignupRules(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	in := accounts.SignupRules{Policy: formVal(r, "registro")}
	domains, err := accounts.ParseDomains(r.PostFormValue("dominios"))
	if err == nil {
		in.Domains = domains
		in.Blocked, err = accounts.ParseDomains(r.PostFormValue("bloqueados"))
	}
	if err == nil && (in.Policy == auth.SignupInvite || in.Policy == auth.SignupClosed) && !slices.ContainsFunc(signupPolicies(r.Context(), s.cfg.Signup), func(o vbase.AuditOption) bool { return o.Value == in.Policy }) {
		in.Policy = "" // la configuración ya cierra tanto o más
	}
	if err == nil {
		err = s.accounts.SetSignupRules(r.Context(), c, in, s.cfg.SignupDomains)
	}
	if accounts.KindOf(err) == accounts.KindInvalid { // se devuelve lo escrito
		vm, ok := s.signupAdminVM(w, r, u, c)
		if !ok {
			return
		}
		vm.Policy, vm.Domains, vm.Blocked, vm.Error = formVal(r, "registro"), r.PostFormValue("dominios"), r.PostFormValue("bloqueados"), accounts.Mensaje(r.Context(), err)
		s.render(w, r, http.StatusUnprocessableEntity, vadmin.AdminSignupPage(vm))
		return
	}
	s.finish(w, r, vbase.SignupAdminPath, err, textos.OrgASignupSaved.T(r.Context()))
}
