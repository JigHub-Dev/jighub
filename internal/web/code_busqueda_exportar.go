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
	"jighub/internal/tope"
)

var searchCSVLimiter = newWindowLimiter(csvPerMinute, time.Minute)

var searchCSVHeader = []string{"archivo", "linea", "texto", "direccion"}

// permaURL es la misma búsqueda fijada en el @N que se miró.
func (vm TextVM) permaURL() string {
	c := vm
	c.En = at(vm.Tx)
	return c.textURL(vm.Q, 1)
}

// csvURL descarga las coincidencias de esta búsqueda.
func (vm TextVM) csvURL() string { return vm.permaURL() + "&formato=csv" }

// savedQuery es la consulta tal como se guarda para avisar: ceñida a este proyecto.
func (vm TextVM) savedQuery() string {
	q := "proyecto:" + strings.TrimPrefix(vm.Base, "/") + " " + vm.Q
	if vm.Trunk != "" {
		q += " tronco:" + vm.Trunk
	}
	return q
}

// searchCSVRows son las filas de res y cuántas líneas coincidentes hay en total (las que no caben no se arman).
func searchCSVRows(res []codesearch.FileResult, l codeLinks, baseURL string) (rows [][]string, total int, capped bool) {
	baseURL = strings.TrimRight(baseURL, "/")
	for _, fr := range res {
		capped = capped || fr.Found.Capped
		href := baseURL + l.PermaFile(fr.Path)
		for _, b := range fr.Found.Blocks {
			for _, line := range b {
				if !line.Hit {
					continue
				}
				if total++; len(rows) >= csvRowCap {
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
func (s *Server) searchCSV(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if s.csvThrottled(w, r, searchCSVLimiter, *u) {
		return
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "buscar", "Buscar", Crumb{Label: "Buscar"})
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
		s.fail(w, r, http.StatusTooManyRequests, "Demasiadas búsquedas seguidas", "Espera un momento y vuelve a descargarlo.")
		return
	case vm.State == "indexando":
		s.fail(w, r, http.StatusConflict, "El índice se está armando", "Vuelve a la búsqueda y descárgalo cuando aparezcan los resultados.")
		return
	case vm.State != "resultados" && vm.State != "sin" && vm.State != "parcial":
		s.fail(w, r, http.StatusBadRequest, "No hay nada que descargar", "Haz primero una búsqueda con resultados.")
		return
	}
	rows, total, capped := searchCSVRows(vm.all, codeLinks{Base: vm.Base, Trunk: vm.Trunk, Tx: vm.Tx}, s.cfg.BaseURL)
	partial, cut := vm.partial(), vm.Cut
	tope.Heavy.Yield(ctx, searchPageMemory)
	d := startCSV(w, "busqueda-"+ref.Project.Slug, searchCSVHeader, total)
	for _, row := range rows {
		d.write(row)
	}
	if partial || cut {
		d.note("Incompleto: la búsqueda se cortó antes de mirarlo todo. Acótala con ruta: y vuelve a descargarlo.")
	}
	if capped {
		d.note("De algún archivo van solo las primeras coincidencias.")
	}
	d.finish(r)
}
