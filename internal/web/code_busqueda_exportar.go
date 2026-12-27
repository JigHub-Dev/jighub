package web

// Llevarse una búsqueda: su enlace permanente (con el @N fijado) y sus coincidencias en CSV. Es la misma búsqueda que la
// pantalla, con sus permisos, cuota y topes; las líneas van con las claves reconocidas tapadas.

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/claves"
	"jighub/internal/codesearch"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

var searchCSVLimiter = newWindowLimiter(vbase.CsvPerMinute, time.Minute)

var searchCSVHeader = []string{"archivo", "linea", "texto", "direccion"} // idioma: no (columnas del CSV, las leen programas)

// searchCSVRows son las filas de res y cuántas líneas coincidentes hay en total (las que no caben no se arman).
func searchCSVRows(res []codesearch.FileResult, l vbase.CodeLinks, baseURL string) (rows [][]string, total int, capped bool) {
	baseURL = strings.TrimRight(baseURL, "/")
	for _, fr := range res {
		capped = capped || fr.Found.Capped
		href := baseURL + l.PermaFile(fr.Path)
		for _, b := range fr.Found.Blocks {
			for _, line := range b {
				if !line.Hit {
					continue
				}
				if total++; len(rows) >= vbase.CsvRowCap {
					continue
				}
				n := strconv.Itoa(line.N)
				rows = append(rows, []string{csvText(fr.Path), n, csvText(claves.Redact(line.Text)), href + "#L" + n})
			}
		}
	}
	return rows, total, capped
}

// searchCSV es `/buscar?modo=texto&…&formato=csv`. Pide sesión, como las demás descargas.
func (s *Server) searchCSV(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if s.csvThrottled(w, r, searchCSVLimiter, *u) {
		return
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "buscar", textos.ComunBuscar.T(ctx), vbase.Crumb{Label: textos.ComunBuscar.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm, err := s.buildTextVM(ctx, r, ref, pg)
	codesearch.Leave(ctx)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	switch {
	case vm.Spent != nil:
		s.fail(w, r, http.StatusTooManyRequests, textos.EntregaADemasiadasBusquedas.T(ctx), textos.EntregaAEsperaDescarga.T(ctx))
		return
	case vm.State == "indexando":
		s.fail(w, r, http.StatusConflict, textos.EntregaAIndiceArmandose.T(ctx), textos.EntregaAVuelveDescarga.T(ctx))
		return
	case vm.State != "resultados" && vm.State != "sin" && vm.State != "parcial":
		s.fail(w, r, http.StatusBadRequest, textos.EntregaANadaDescargar.T(ctx), textos.EntregaAHazBusqueda.T(ctx))
		return
	}
	rows, total, capped := searchCSVRows(vm.All, vbase.CodeLinks{Base: vm.Base, Trunk: vm.Trunk, Tx: vm.Tx}, s.cfg.BaseURL)
	partial, cut := vm.Partial(), vm.Cut
	tope.Heavy.Yield(ctx, searchPageMemory)
	d := startCSV(w, "busqueda-"+ref.Project.Slug, searchCSVHeader, total)
	for _, row := range rows {
		d.write(row)
	}
	if partial || cut {
		d.note(textos.EntregaACSVIncompleto.T(ctx))
	}
	if capped {
		d.note(textos.EntregaACSVPrimeras.T(ctx))
	}
	d.finish(r)
}
