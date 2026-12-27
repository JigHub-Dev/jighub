package web

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// «Descargar los datos de la organización» (internal/accounts/exportar_org.go). Pide confirmar quién eres: lleva miembros,
// accesos.

func init() {
	vbase.AuditText(audit.OrgExported, textos.EntregaDAuditOrgExport)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/exportar.json", s.heavy(fixed(exportMemory), s.acct(s.fresh(s.orgExportDownload))))
	})
}

func (s *Server) orgExportDownload(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	data, err := s.accounts.ExportOrg(r.Context(), c, org, strings.TrimSuffix(s.cfg.BaseURL, "/"))
	if err != nil {
		var ae *accounts.Error
		if errors.As(err, &ae) && ae.Kind == accounts.KindForbidden {
			s.fail(w, r, http.StatusForbidden, textos.EntregaDOwnersOnly.T(r.Context()), textos.EntregaDOwnersDownload.T(r.Context()))
			return
		}
		slog.ErrorContext(r.Context(), "no se pudieron juntar los datos de la organización", "org", org.Slug, "usuario", u.Handle, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaDNoData.T(r.Context()), textos.EntregaDOurFaultRetry.T(r.Context()))
		return
	}
	noStore(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="jighub-organizacion-`+org.Slug+`.json"`)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(data)
}
