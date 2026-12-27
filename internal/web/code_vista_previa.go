package web

import (
	"context"
	"net/http"

	"jighub/internal/celdas"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Vista previa al editar: Markdown, tablas CSV y TSV, mapas GeoJSON y cuadernos .ipynb. Usa los mismos visores y el mismo
// limpiador que la página del archivo, y las mismas direcciones relativas del @N con que se abrió el editor. El texto es de
// quien escribe y todavía no está en el tronco: no se ejecuta nada, no se escribe en jig y el HTML que sale va dentro de un
// contenedor con hx-disable (code_readme_editor.templ).

// previewPost devuelve el fragmento de la vista previa en vivo. No lee ni escribe nada en jig.
func (s *Server) previewPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	fail := func(status int, msg string) { s.writeJSON(w, status, map[string]string{"error": msg}) }
	if live := s.edicion.previewLimiter(); !live.allow(u.ID.String()) {
		fail(http.StatusTooManyRequests, textos.CodigoVerVistaNoPierde.T(r.Context(), overRate(w, r, live, u.ID.String(), vcodigo.PreviewTries)))
		return
	}
	f := readEditForm(r)
	rel, err := vcodigo.CheckEditPath(f.Path)
	if err != nil || vcodigo.PreviewKind(rel) == "" {
		fail(http.StatusUnprocessableEntity, textos.CodigoVerVistaTipos.T(r.Context()))
		return
	}
	if f.Base == 0 {
		fail(http.StatusUnprocessableEntity, textos.CodigoVerFaltaPunto.T(r.Context()))
		return
	}
	html, problem := vcodigo.RenderPreview(r.Context(), ref.Base(), f.Base, rel, f.Content)
	if problem != nil {
		fail(problem.Status, problem.Msg)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	html = s.markMissingImages(r.Context(), ref.Project, f.Base, vbase.CodeLinks{Base: ref.Base()}.RawBase(f.Base), html)
	_, _ = w.Write([]byte(md.ForTheme(html, ui.TemaDe(r.Context()))))
}

// editCellDiff es la comparación por celdas, escrita, de un CSV, un TSV o un cuaderno que se está editando; «» si el archivo
// no tiene celdas o antes era otra cosa. before es nil en un archivo nuevo. Va como texto: la plantilla lo escapa.
func editCellDiff(ctx context.Context, orig, rel string, before, after []byte) string {
	if kind := cellsKind(rel); kind == "" || kind == "documento" { // un documento o un mapa se ven en la vista previa
		return ""
	}
	if orig == "" {
		orig = rel
	} else if cellsKind(orig) != cellsKind(rel) {
		return ""
	}
	held, release, err := tope.Heavy.TryReserve(ctx, capped(cellsMemory))
	if err != nil {
		return textos.CodigoVerSinCeldasOcupado.T(ctx)
	}
	defer release()
	res := celdas.Compare(celdas.ForWeb(held), orig, rel, before, after)
	return res.TextIn(ctx)
}
