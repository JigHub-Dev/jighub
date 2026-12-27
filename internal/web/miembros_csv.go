package web

// «Descargar CSV» de la lista de miembros, con el filtro de la pantalla (internal/accounts/miembros_exportar.go).

import (
	"log/slog"
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/miembros.csv", s.acct(s.orgMembersCSV))
	})
	vbase.AuditText(audit.MembersExported, textos.OrgDAuditMembersCSV)
}

func (s *Server) orgMembersCSV(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	// Como en la pantalla: un rol o un tipo que no existen se ignoran.
	f := accounts.MemberFilter{Text: r.URL.Query().Get("q"), Role: r.URL.Query().Get("rol"), Kind: r.URL.Query().Get("tipo")}
	if f.Valid() != nil {
		f = accounts.MemberFilter{}
	}
	rows, err := s.accounts.ExportMembers(r.Context(), c, org, f)
	if err != nil {
		slog.ErrorContext(r.Context(), "no se pudo descargar la lista de miembros", "error", err) // idioma: no
		s.fail(w, r, http.StatusInternalServerError, textos.OrgDCantDownloadList.T(r.Context()), textos.OrgAOurFault.T(r.Context()))
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="miembros-`+org.Slug+`.csv"`)
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("\xEF\xBB\xBF")) // para que Excel lea bien las tildes
	if err := accounts.WriteMembersCSV(w, rows); err != nil {
		slog.ErrorContext(r.Context(), "descarga de miembros interrumpida", "error", err)
	}
}
