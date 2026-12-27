package web

// «Accesos» en la administración (/admin/accesos): con qué entra cada cuenta y cuándo se la vio por última vez, con filtros
// para dar con quien no tiene segundo paso o lleva tiempo sin usarla. Es la misma lista que el CSV y «jh instalacion
// cuentas» (internal/cuentas).

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/cuentas"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+vbase.AccessAdminPath, s.adminOnly(s.adminAccess))
	})
}

// signInWays dice con qué puede entrar una cuenta.
func signInWays(ctx context.Context, c cuentas.Cuenta) string {
	var out []string
	if c.Passkeys > 0 {
		out = append(out, textos.OrgANPasskeys.T(ctx, int(c.Passkeys)))
	}
	if c.Totp {
		out = append(out, textos.OrgACode.T(ctx))
	}
	if c.Entradas > 0 {
		out = append(out, textos.OrgANIdentity.T(ctx, int(c.Entradas)))
	}
	if len(out) == 0 {
		if c.Tipo == "agent" {
			return textos.OrgATokensOnly.T(ctx)
		}
		return textos.OrgANoSignInWay.T(ctx)
	}
	return strings.Join(out, ", ")
}

func accessRow(ctx context.Context, c cuentas.Cuenta) vadmin.AdminAccessRow {
	seen := textos.OrgANoActivity.T(ctx)
	if c.Actividad != nil {
		seen = textos.OrgALastActivity.T(ctx, c.Actividad.UTC().Format(time.DateOnly))
	}
	return vadmin.AdminAccessRow{Handle: c.Usuario, Way: signInWays(ctx, c), Seen: seen, Agent: c.Tipo == "agent", Admin: c.Administra,
		Disabled: c.Desactivada, NoSecondStep: c.Tipo != "agent" && !c.Totp && c.Passkeys == 0,
		Sessions: int(c.Sesiones), Tokens: int(c.Keys)}
}

func (s *Server) adminAccess(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if s.accountList == nil {
		s.notFound(w, r)
		return
	}
	f := instanceAccountsFilter(r.URL.Query().Get)
	list, err := s.accountList(r.Context(), f)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("p"))
	page = max(0, min(page, len(list)/accounts.AdminPageSize))
	if page == 0 { // una anotación por consulta, no por página
		ev := audit.Event{Action: audit.InstanceAccountsRead, ResourceKind: "instance", ResourceID: "cuentas", IP: c.IP, Detail: map[string]any{"cuentas": len(list), "origen": "web"}}
		if err := audit.Write(r.Context(), s.q, ev.By(c.Actor)); err != nil {
			slog.WarnContext(r.Context(), "accesos: no se pudo anotar", "error", err)
		}
	}
	q := url.Values{}
	if f.Administran {
		q.Set("administran", "1")
	}
	if f.SinSegundoPaso {
		q.Set("sin-segundo-paso", "1")
	}
	vm := vadmin.AdminAccessVM{Page: s.adminPage(w, r, u, textos.OrgASignIns.T(r.Context()), textos.OrgASignIns.T(r.Context())), Total: len(list), Admins: f.Administran, No2FA: f.SinSegundoPaso}
	if f.SinActividad > 0 {
		vm.Days = strconv.Itoa(f.SinActividad)
		q.Set("sin-actividad", vm.Days)
	}
	vm.Filtered = len(q) > 0
	vm.CSV = withQuery("/admin/cuentas.csv", q)
	at := func(n int) string {
		v := url.Values{}
		for k := range q {
			v.Set(k, q.Get(k))
		}
		if n > 0 {
			v.Set("p", strconv.Itoa(n))
		}
		return withQuery(vbase.AccessAdminPath, v)
	}
	from := page * accounts.AdminPageSize
	to := min(from+accounts.AdminPageSize, len(list))
	for _, x := range list[from:to] {
		vm.Rows = append(vm.Rows, accessRow(r.Context(), x))
	}
	if page > 0 {
		vm.Prev = at(page - 1)
	}
	if to < len(list) {
		vm.Next = at(page + 1)
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, vadmin.AdminAccessPage(vm))
}

func withQuery(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}
