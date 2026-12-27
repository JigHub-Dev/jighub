package web

// Revisión de accesos en CSV (`/admin/cuentas.csv`): lo mismo que «jighub admin cuentas», para guardarlo o pasarlo a una
// auditoría. Sin correos ni nombres completos.

import (
	"context"
	"encoding/csv"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/cuentas"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /admin/cuentas.csv", s.adminOnly(s.adminAccountsCSV))
	})
	vbase.AuditLabels[audit.InstanceAccountsRead] = textos.CuentasDatosAuditListaAccesos.En(idioma.ES)
}

// SetInstanceAccounts conecta la lista: la usan /admin y la API.
func (s *Server) SetInstanceAccounts(f func(context.Context, cuentas.Filtro) ([]cuentas.Cuenta, error)) {
	s.accountList = f
	s.api.SetInstanceAccounts(f)
}

// instanceAccountsFilter lee ?administran=1&sin-segundo-paso=1&sin-actividad=90; lo que no se entiende no filtra.
func instanceAccountsFilter(get func(string) string) (f cuentas.Filtro) {
	f.Administran, f.SinSegundoPaso = get("administran") != "", get("sin-segundo-paso") != ""
	if n, err := strconv.Atoi(get("sin-actividad")); err == nil && n > 0 && n <= cuentas.MaxDias {
		f.SinActividad = n
	}
	return f
}

func (s *Server) adminAccountsCSV(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if s.accountList == nil {
		s.notFound(w, r)
		return
	}
	list, err := s.accountList(r.Context(), instanceAccountsFilter(r.URL.Query().Get))
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	ev := audit.Event{Action: audit.InstanceAccountsRead, ResourceKind: "instance", ResourceID: "cuentas", IP: c.IP, Detail: map[string]any{"cuentas": len(list)}}
	if err := audit.Write(r.Context(), s.q, ev.By(c.Actor)); err != nil {
		slog.WarnContext(r.Context(), "lista de accesos: no se pudo anotar", "error", err)
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="jighub-accesos-`+time.Now().UTC().Format(time.DateOnly)+`.csv"`)
	writeAccessCSV(r.Context(), csv.NewWriter(w), list)
}

func writeAccessCSV(ctx context.Context, out *csv.Writer, list []cuentas.Cuenta) {
	yes := func(b bool) string {
		if b {
			return textos.CuentasDatosCSVSi.T(ctx)
		}
		return textos.CuentasDatosCSVNo.T(ctx)
	}
	n := func(v int64) string { return strconv.FormatInt(v, 10) }
	_ = out.Write([]string{textos.CuentasDatosCSVUsuario.T(ctx), textos.CuentasDatosCSVTipo.T(ctx), textos.CuentasDatosCSVAdministra.T(ctx), textos.CuentasDatosCSVDesactivada.T(ctx), textos.CuentasDatosCSVCodigo.T(ctx), textos.CuentasDatosCSVPasskeys.T(ctx), textos.CuentasDatosCSVExternas.T(ctx), textos.CuentasDatosCSVSesiones.T(ctx), textos.CuentasDatosCSVTokens.T(ctx), textos.CuentasDatosCSVActividad.T(ctx)})
	for _, c := range list {
		seen := ""
		if c.Actividad != nil {
			seen = c.Actividad.UTC().Format(time.DateOnly)
		}
		_ = out.Write([]string{c.Usuario, c.Tipo, yes(c.Administra), yes(c.Desactivada), yes(c.Totp), n(c.Passkeys), n(c.Entradas), n(c.Sesiones), n(c.Keys), seen})
	}
	out.Flush()
}
