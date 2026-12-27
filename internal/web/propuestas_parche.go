package web

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

// Descargar una propuesta: su dirección acabada en .diff (solo el diff) o en .patch (además, la cabecera para `git am`). Las ve
// quien ve la propuesta.

// parcheDe parte «12.patch» en el número y la extensión.
func parcheDe(last string) (n, ext string, ok bool) {
	n, ext, ok = strings.Cut(last, ".")
	return n, ext, ok && (ext == "patch" || ext == "diff")
}

func (s *Server) propPatch(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, ext string) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	ctx, release, err := s.props.ReserveView(r.Context(), pr) // el mismo tope que verla
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	cs, err := s.props.Changes(ctx, pr, 0)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoLeimosLosCambios.T(ctx), proposals.Mensaje(ctx, err))
		return
	}
	body, err := proposals.Patch(cs)
	if err != nil { // solo pasa si se borró la copia
		s.fail(w, r, http.StatusGone, textos.RevisionPropuestasYaNoSePuedeDescargar.T(ctx), proposals.Mensaje(ctx, err))
		return
	}
	if ext == "patch" {
		body = append([]byte(proposals.PatchMail(pr)), body...)
	}
	tope.Heavy.Yield(ctx, int64(cap(body))) // quien lea despacio no retiene lo de armarlo
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", `attachment; filename="`+ref.Project.Slug+"-"+strconv.Itoa(pr.Number)+"."+ext+`"`)
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

// propSummaryOrPatch es la dirección de una propuesta: su página o, con extensión, el archivo que se descarga.
func (s *Server) propSummaryOrPatch(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if n, ext, ok := parcheDe(r.PathValue("n")); ok {
		r.SetPathValue("n", n)
		s.propPatch(w, r, ref, ext)
		return
	}
	s.propSummary(w, r, ref, u)
}
