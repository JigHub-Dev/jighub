package web

// «Archivo entero» en un diff: de dónde saca la isla las líneas que el diff no trae (web/src/js/entero.js).

import (
	"net/http"
	"strconv"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// wholeAt es el crudo de un archivo en @tx, con {path} donde va la ruta.
func wholeAt(ref *ProjectRef, tx uint64) string {
	return codeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: tx}.Raw("") + "{path}"
}

// viewAt es la página de un archivo en @tx, con {path} donde va la ruta: la isla enlaza cada archivo del diff.
func viewAt(ref *ProjectRef, tx uint64) string {
	return codeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: tx}.File("") + "{path}"
}

// propWhole es lo mismo en una propuesta, cuyos archivos no están en ningún @N; pide sesión, como comparar por celdas.
func propWhole(vm PropVM) string {
	if vm.CV.User == nil {
		return ""
	}
	return vm.Base() + "/diff.json?v=" + strconv.Itoa(vm.P.Rev) + "&entero=1&archivo={path}"
}

// propWholeFile es el archivo como lo deja la versión actual de la propuesta, en texto plano. Quien llama ya comprobó que se
// ve la propuesta.
func (s *Server) propWholeFile(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, pr proposals.Proposal) {
	if u == nil {
		s.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Entra para ver el archivo entero."})
		return
	}
	file, err := cleanPath(r.URL.Query().Get("archivo"))
	if err != nil || file == "" || r.URL.Query().Get("v") != strconv.Itoa(pr.Rev) {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Esa versión ya no es la actual: recarga la página."})
		return
	}
	ctx, release, err := s.props.ReserveSides(r.Context(), pr, 0)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	sides, found, err := s.props.FileSides(ctx, ref.Project, pr, file, proposals.CurrentLimits().FileBytes)
	switch {
	case err != nil:
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, "No pudimos leer el archivo de la propuesta.", err)})
	case !found || sides.After == nil:
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "No hay archivo que enseñar."})
	default:
		h := w.Header()
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		_, _ = w.Write(sides.After)
	}
}
