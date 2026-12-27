package web

// El color de sintaxis de lo que se está escribiendo en el editor (docs/diseno/COLOR-EN-EL-EDITOR.md). No lee ni escribe nada:
// colorea el texto que llega con el resaltador del diff y contesta en sus mismos tramos, nunca HTML. Sigue al interruptor del
// color del diff (JIGHUB_DIFF_COLOR).

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/authz"
	"jighub/internal/highlight"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

const (
	// maxColourText es lo más que mide un archivo que se colorea al escribir (TOPE_COLOR en web/src/islands/editor-color.js).
	maxColourText = 64 << 10
	maxColourForm = 256 << 10
)

// colourText devuelve los tramos de cada línea de content, o nil si no hay color que dar. Se pregunta como un diff en el que
// todo es nuevo: así el lenguaje, los topes y el formato son los del diff.
func colourText(ctx context.Context, path, content string) []string {
	lines := strings.Split(content, "\n")
	const header = 3
	hl := highlight.Diff(ctx, path, "", "---\n+++\n@@ -0,0 +1,"+strconv.Itoa(len(lines))+" @@\n+"+strings.Join(lines, "\n+"))
	if len(hl) != header+len(lines) {
		return nil
	}
	return hl[header:]
}

func (s *Server) editColour(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, up *store.User) {
	r, ok := s.mayWrite(w, r, ref, up, authz.ProjectPropose)
	if !ok {
		return
	}
	if !s.cfg.DiffColor {
		s.writeJSON(w, http.StatusOK, map[string]bool{"off": true})
		return
	}
	if l := s.edicion.colourLimiter(); !l.allow(up.ID.String()) {
		s.writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": overRate(w, r, l, up.ID.String(), "peticiones de color del editor")})
		return
	}
	if !subidas.OnlyType(r, "application/x-www-form-urlencoded") {
		s.writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": textos.CodigoEditarSoloForm.T(r.Context())})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxColourForm)
	content := vbase.ToLF(r.PostFormValue("contenido"))
	var hl []string
	if path, err := vcodigo.CheckEditPath(r.PostFormValue("ruta")); err == nil && len(content) <= maxColourText && utf8.ValidString(content) {
		hl = colourText(r.Context(), path, content)
	}
	s.writeJSON(w, http.StatusOK, map[string][]string{"hl": hl})
}
