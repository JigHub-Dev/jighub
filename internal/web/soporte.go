package web

// Informe de soporte de la instalación (`/admin/diagnostico`): el mismo texto que «jighub admin diagnostico», para leerlo o,
// con ?descargar=1, bajarlo como archivo. No lleva secretos ni datos personales; lo arma cmd/jighub.

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

const supportPath = "/admin/diagnostico"

// supportTimeout acota el informe: sale a la red a mirar jigd, el correo y la dirección pública.
const supportTimeout = 40 * time.Second

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+supportPath, s.adminOnly(s.adminSupportReport))
	})
	vbase.AuditText(audit.SupportReportRead, textos.ProyectoVariosAudSoporte)
}

// SetSupportReport conecta quien arma el informe: lo enseñan /admin y la API.
func (s *Server) SetSupportReport(f func(context.Context) string) {
	s.support = f
	s.api.SetSupportReport(f)
}

func (s *Server) adminSupportReport(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if s.support == nil {
		s.notFound(w, r)
		return
	}
	ev := audit.Event{Action: audit.SupportReportRead, ResourceKind: "instance", ResourceID: "soporte", IP: c.IP}
	if err := audit.Write(r.Context(), s.q, ev.By(c.Actor)); err != nil {
		slog.WarnContext(r.Context(), "informe de soporte: no se pudo anotar", "error", err) // con la base caída es cuando más se pide
	}
	ctx, cancel := context.WithTimeout(r.Context(), supportTimeout)
	defer cancel()
	report := s.support(ctx)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("descargar") != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+supportFileName(r.Context(), time.Now())+`"`)
	}
	_, _ = io.WriteString(w, report)
}

func supportFileName(ctx context.Context, now time.Time) string {
	name := "jighub-support-"
	if idioma.Actual(ctx) == idioma.ES {
		name = "jighub-soporte-"
	}
	return name + now.UTC().Format("2006-01-02") + ".txt"
}
