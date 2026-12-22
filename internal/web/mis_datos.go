package web

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
)

// Ajustes → Tus datos: descargar lo que jighub guarda de la persona (internal/accounts/mis_datos.go).

const myDataPath = "/ajustes/datos"

func init() {
	auditLabels[audit.AccountExported] = "Descargó sus datos"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+myDataPath, s.acct(s.myDataPage))
		g.HandleFunc("GET "+myDataPath+"/descargar", s.heavy(fixed(exportMemory), s.acct(s.myDataDownload)))
	})
}

func (s *Server) myDataPage(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	s.render(w, r, http.StatusOK, myDataPage(s.pageFor(w, r, u, "Tus datos", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Tus datos"}), closingOpen, s.cfg.AbuseContact))
}

// myDataDownload pide confirmar antes: el archivo lleva correos, direcciones IP y todo lo escrito. Tras confirmar vuelve a la
// página, y desde ahí se descarga.
func (s *Server) myDataDownload(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.confirmedFor(w, r, u, myDataPath) {
		return
	}
	data, err := s.accounts.Export(r.Context(), c, strings.TrimSuffix(s.cfg.BaseURL, "/"))
	if err != nil {
		slog.ErrorContext(r.Context(), "no se pudieron juntar los datos de la cuenta", "usuario", u.Handle, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos juntar tus datos", "Es un fallo nuestro; inténtalo de nuevo.")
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
