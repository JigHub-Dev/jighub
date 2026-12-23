package web

// Uso de la API por token y por aplicación (docs/diseno/uso-de-la-api.md): las pantallas. Cada una pide lo mismo que la
// página de la que cuelga: la propia cuenta, administrar el agente o poder editar la aplicación.

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/apiusage"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /ajustes/tokens/uso", s.acct(s.tokenUsageView))
		g.HandleFunc("GET /ajustes/agentes/{handle}/uso", s.acct(s.agentUsageView))
		g.HandleFunc("GET /orgs/{org}/agentes/{handle}/uso", s.acct(s.agentUsageView))
		g.HandleFunc("GET /ajustes/desarrollador/aplicaciones/{id}/uso", s.acct(s.appUsageView))
		g.HandleFunc("GET /orgs/{org}/aplicaciones/{id}/uso", s.acct(s.appUsageView))
	})
}

// FlushUsage escribe las cuentas de la API que queden en memoria; se llama al apagar, ya sin peticiones.
func (s *Server) FlushUsage(ctx context.Context) error { return s.usage.Flush(ctx) }

func usageDays(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("dias"))
	return apiusage.Days(n)
}

func (s *Server) accountUsagePage(w http.ResponseWriter, r *http.Request, vm vadmin.UsageVM, account store.User) {
	now := time.Now()
	vm.Days = usageDays(r)
	vm.Since = apiusage.Since(now, vm.Days)
	subjects, err := apiusage.ByUser(r.Context(), s.q, account.ID, vm.Since, now)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las cifras de uso", err.Error())
		return
	}
	vm.Subjects = subjects
	noStore(w)
	s.render(w, r, http.StatusOK, vadmin.UsagePage(vm))
}

func (s *Server) tokenUsageView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	vm := vadmin.UsageVM{
		Page:    s.pageFor(w, r, u, "Uso de la API", "ajustes", vbase.Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, vbase.Crumb{Label: "Tokens", Href: "/ajustes/tokens"}, vbase.Crumb{Label: "Uso"}),
		Heading: "Uso de la API",
		Intro:   "Las peticiones de tus tokens y de las aplicaciones que autorizaste. Solo tú ves esto.",
		Back:    "/ajustes/tokens",
	}
	s.accountUsagePage(w, r, vm, u)
}

func (s *Server) agentUsageView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok {
		return
	}
	vm := vadmin.UsageVM{
		Page:    s.pageFor(w, r, u, "Uso de "+a.Handle, "ajustes", vbase.Crumb{Label: "Agente " + a.Handle, Href: base}, vbase.Crumb{Label: "Uso"}),
		Heading: "Uso de la API de @" + a.Handle,
		Intro:   "Las peticiones de los tokens de este agente. Lo ve quien puede administrarlo.",
		Back:    base,
	}
	s.accountUsagePage(w, r, vm, a)
}

func (s *Server) appUsageView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	id, orgSlug, ok := s.appCtx(w, r, u, c)
	if !ok {
		return
	}
	app, _, err := s.oauth.App(r.Context(), c, id)
	if err != nil {
		s.notFound(w, r)
		return
	}
	base := appBase(orgSlug) + "/" + id.String()
	now := time.Now()
	vm := vadmin.UsageVM{
		Page:    s.pageFor(w, r, u, "Uso de "+app.Name, "ajustes", vbase.Crumb{Label: app.Name, Href: base}, vbase.Crumb{Label: "Uso"}),
		Heading: "Uso de la API de " + app.Name,
		Intro:   "La suma de todas las personas que autorizaron la aplicación. No se dice quiénes son.",
		Back:    base,
		Days:    usageDays(r),
	}
	vm.Since = apiusage.Since(now, vm.Days)
	total, err := apiusage.ByApp(r.Context(), s.q, id, vm.Since)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las cifras de uso", err.Error())
		return
	}
	vm.App = &total
	noStore(w)
	s.render(w, r, http.StatusOK, vadmin.UsagePage(vm))
}
