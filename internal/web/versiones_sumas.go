package web

import (
	"net/http"
	"slices"
	"strings"

	"jighub/internal/releases"
	"jighub/internal/store"
)

// relSumsName es el archivo que no existe en disco: las sumas de todo lo que se puede bajar de una versión, para
// `sha256sum -c SHA256SUMS`. Un adjunto con ese nombre gana: quien lo sube quiere que se baje el suyo.
const relSumsName = "SHA256SUMS"

// relSums escribe las sumas. Devuelve false, sin escribir nada, si la versión trae un adjunto con ese nombre.
func (s *Server) relSums(w http.ResponseWriter, r *http.Request, p store.Project, rel releases.Release) bool {
	ctx := r.Context()
	assets, err := s.rels.Assets(ctx, rel.ID)
	if err == nil {
		var attached []releases.Attachment
		if attached, err = s.rels.Attachments(ctx, rel.ID); err == nil {
			sums := map[string]string{} // nombre → suma; lo generado gana, como al bajarlo por su nombre
			for _, a := range attached {
				if strings.EqualFold(a.Name, relSumsName) {
					return false
				}
				sums[a.Name] = a.SHA256
			}
			for _, a := range assets {
				if a.State == "ready" {
					sums[a.Name] = a.SHA256
				}
			}
			if len(sums) == 0 {
				s.notFound(w, r)
				return true
			}
			names := make([]string, 0, len(sums))
			for n := range sums {
				names = append(names, n)
			}
			slices.Sort(names)
			var b strings.Builder
			for _, n := range names {
				b.WriteString(sums[n] + "  " + n + "\n")
			}
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			relCache(h, p, rel.Draft)
			h.Set("Content-Type", "text/plain; charset=utf-8")
			h.Set("Content-Disposition", `attachment; filename="`+relSumsName+`"`)
			_, _ = w.Write([]byte(b.String()))
			return true
		}
	}
	s.logErr(r, err)
	s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las versiones", err.Error())
	return true
}
