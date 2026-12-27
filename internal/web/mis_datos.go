package web

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// Ajustes → Tus datos: descargar lo que jighub guarda de la persona (internal/accounts/mis_datos.go).

const myDataPath = "/ajustes/datos"

func init() {
	vbase.AuditLabels[audit.AccountExported] = textos.CuentasDatosAuditDescargoDatos.En(idioma.ES)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+myDataPath, s.acct(s.myDataPage))
		g.HandleFunc("GET "+myDataPath+"/descargar", s.heavy(fixed(exportMemory), s.acct(s.myDataDownload)))
	})
}

func (s *Server) myDataPage(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	ctx := r.Context()
	title := textos.CuentasDatosTusDatos.T(ctx)
	page := s.pageFor(w, r, u, title, "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(ctx), Href: "/ajustes/perfil"}, vbase.Crumb{Label: title})
	s.render(w, r, http.StatusOK, vcuentas.MyDataPage(page, vbase.ClosingOpen, s.cfg.AbuseContact))
}

// myDataDownload entrega el archivo con la sesión web, sin «Confirma que eres tú»: las descargas no la piden (docs/DECISIONES.md,
// 2026-12-23), sabiendo que lleva correos, direcciones IP y todo lo escrito. No hay ruta de API: es de la persona.
func (s *Server) myDataDownload(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	data, err := s.accounts.Export(r.Context(), c, strings.TrimSuffix(s.cfg.BaseURL, "/"))
	if err != nil {
		slog.ErrorContext(r.Context(), "no se pudieron juntar los datos de la cuenta", "usuario", u.Handle, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoJuntarDatos.T(r.Context()), textos.CuentasDatosFalloNuestro.T(r.Context()))
		return
	}
	noStore(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="jighub-datos-`+u.Handle+`.json"`)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(data)
}
