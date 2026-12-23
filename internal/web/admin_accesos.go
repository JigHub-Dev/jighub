package web

// «Accesos» en la administración (/admin/accesos): con qué entra cada cuenta y cuándo se la vio por última vez, con filtros
// para dar con quien no tiene segundo paso o lleva tiempo sin usarla. Es la misma lista que el CSV y «jh instalacion
// cuentas» (internal/cuentas).

import (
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
)

const accessAdminPath = "/admin/accesos"

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+accessAdminPath, s.adminOnly(s.adminAccess))
	})
}

// AdminAccessVM es la página.
type AdminAccessVM struct {
	Page
	Rows          []AdminAccessRow
	Total         int
	Admins, No2FA bool
	Days          string // días sin actividad; vacío: sin filtrar
	Prev, Next    string
	CSV           string // la misma selección, para bajarla
	Filtered      bool
}

// AdminAccessRow es una cuenta.
type AdminAccessRow struct {
	Handle, Way, Seen      string
	Agent, Admin, Disabled bool
	NoSecondStep           bool
	Sessions, Tokens       int
}

// signInWays dice con qué puede entrar una cuenta.
func signInWays(c cuentas.Cuenta) string {
	var out []string
	if c.Passkeys > 0 {
		out = append(out, plural(int(c.Passkeys), "passkey", "passkeys"))
	}
	if c.Totp {
		out = append(out, "código de verificación")
	}
	if c.Entradas > 0 {
		out = append(out, plural(int(c.Entradas), "identidad externa", "identidades externas"))
	}
	if len(out) == 0 {
		if c.Tipo == "agent" {
			return "solo tokens"
		}
		return "sin passkey, código ni identidad externa"
	}
	return strings.Join(out, ", ")
}

func accessRow(c cuentas.Cuenta) AdminAccessRow {
	seen := "sin actividad anotada"
	if c.Actividad != nil {
		seen = "última actividad " + c.Actividad.UTC().Format(time.DateOnly)
	}
	return AdminAccessRow{Handle: c.Usuario, Way: signInWays(c), Seen: seen, Agent: c.Tipo == "agent", Admin: c.Administra,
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
	vm := AdminAccessVM{Page: s.adminPage(w, r, u, "Accesos", "Accesos"), Total: len(list), Admins: f.Administran, No2FA: f.SinSegundoPaso}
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
		return withQuery(accessAdminPath, v)
	}
	from := page * accounts.AdminPageSize
	to := min(from+accounts.AdminPageSize, len(list))
	for _, x := range list[from:to] {
		vm.Rows = append(vm.Rows, accessRow(x))
	}
	if page > 0 {
		vm.Prev = at(page - 1)
	}
	if to < len(list) {
		vm.Next = at(page + 1)
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, adminAccessPage(vm))
}

func withQuery(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}
