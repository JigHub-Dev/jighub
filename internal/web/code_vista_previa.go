package web

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"

	"jighub/internal/celdas"
	"jighub/internal/geojson"
	"jighub/internal/marcado"
	"jighub/internal/md"
	"jighub/internal/notebook"
	"jighub/internal/store"
	"jighub/internal/tabular"
	"jighub/internal/tope"
	"jighub/internal/web/ui"
)

// Vista previa al editar: Markdown, tablas CSV y TSV, mapas GeoJSON y cuadernos .ipynb. Usa los mismos visores y el mismo
// limpiador que la página del archivo, y las mismas direcciones relativas del @N con que se abrió el editor. El texto es de
// quien escribe y todavía no está en el tronco: no se ejecuta nada, no se escribe en jig y el HTML que sale va dentro de un
// contenedor con hx-disable (code_readme_editor.templ).

const (
	maxPreviewBytes = 512 << 10 // lo mismo que lee la portada de un proyecto para pintar su README
	editPreviewMax  = 600       // vistas previas en vivo por persona en la ventana: una por segundo de escritura

	previewKindsMsg = "La vista previa es para Markdown, CSV, TSV, GeoJSON y cuadernos .ipynb con una ruta válida."
)

// previewKind dice qué vista previa tiene una ruta: «md», «tabla», «mapa», «cuaderno» o «» (ninguna).
// web/src/islands/edicion.js (claseVista) repite esta regla.
func previewKind(rel string) string {
	if isMarkdown(rel) || isMarkup(rel) {
		return "md"
	}
	switch strings.ToLower(path.Ext(rel)) {
	case ".csv", ".tsv":
		return "tabla"
	case ".geojson", ".topojson":
		return "mapa"
	case ".ipynb":
		return "cuaderno"
	}
	return ""
}

// renderPreview es el HTML de la vista de content como si fuera el archivo rel. El error dice por qué no se puede pintar.
func renderPreview(ctx context.Context, refBase string, tx uint64, rel, content string) (string, *editErr) {
	if len(content) > maxPreviewBytes {
		return "", &editErr{Msg: "El archivo pasa de 512 KiB: es demasiado grande para la vista previa.", Status: http.StatusRequestEntityTooLarge}
	}
	cannot := func(msg string) (string, *editErr) {
		return "", &editErr{Msg: msg, Status: http.StatusUnprocessableEntity}
	}
	kind := previewKind(rel)
	if kind != "md" && strings.TrimSpace(content) == "" {
		return "", nil
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	l := codeLinks{Base: refBase}
	fv := FileVM{Name: path.Base(rel), Path: rel, L: l, Size: int64(len(content))}
	var out strings.Builder
	switch kind {
	case "md":
		source, convert := []byte(content), marcado.Converter(rel)
		if convert != nil {
			source = convert(source)
		}
		html, err := md.RenderReadme(source, md.HTMLOptions{Ctx: ctx, Dir: dir, FileBase: l.fileBase(tx), RawBase: l.rawBase(tx), FrontMatter: convert == nil})
		if err != nil && !errors.Is(err, md.ErrBusy) {
			return cannot("No pude preparar la vista previa de este texto.")
		}
		return html, nil
	case "tabla":
		var sep rune
		if strings.EqualFold(path.Ext(rel), ".tsv") {
			sep = '\t'
		}
		t, err := tabular.Parse([]byte(content), sep)
		if err != nil {
			return cannot("Todavía no se puede leer como tabla: " + capitalizeEnd(err.Error()))
		}
		fv.V.ID = "ed-vista-tabla"
		tv := tablePage(&fv, &tableData{T: t}, 1)
		if tv.Pages > 1 { // sin páginas: la vista previa enseña la primera y dice cuántas filas hay
			tv.Pages, tv.Next = 1, ""
		}
		fv.V.Table = tv
		if err := tableView(fv).Render(ctx, &out); err != nil {
			return cannot("No pude preparar la vista previa de esta tabla.")
		}
	case "mapa":
		m, err := geojson.Parse([]byte(content))
		if err != nil {
			return cannot("Todavía no se puede dibujar: " + capitalizeEnd(err.Error()))
		}
		fv.V.ID, fv.V.Geo = "ed-vista-mapa", m
		if err := mapView(fv).Render(ctx, &out); err != nil {
			return cannot("No pude preparar la vista previa de este mapa.")
		}
	case "cuaderno":
		parsed, err := notebook.Parse([]byte(content))
		if err != nil {
			return cannot("Todavía no se puede pintar como cuaderno: " + capitalizeEnd(err.Error()))
		}
		nb := buildNotebook(ctx, parsed, md.Options{Dir: dir, FileBase: l.fileBase(tx), RawBase: l.rawBase(tx)})
		if nb.HasHTML { // el aviso del visor manda a «Código», que aquí sería el archivo sin estos cambios
			nb.HasHTML = false
			nb.Notice = strings.TrimSpace(nb.Notice + " Las salidas HTML no se muestran: jighub no ejecuta ni inserta HTML de un cuaderno.")
		}
		fv.V.ID, fv.V.NB = "ed-vista-cuaderno", nb
		if err := notebookView(fv).Render(ctx, &out); err != nil {
			return cannot("No pude preparar la vista previa de este cuaderno.")
		}
	default:
		return cannot(previewKindsMsg)
	}
	return out.String(), nil
}

// previewPost devuelve el fragmento de la vista previa en vivo. No lee ni escribe nada en jig.
func (s *Server) previewPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	fail := func(status int, msg string) { s.writeJSON(w, status, map[string]string{"error": msg}) }
	if live := s.edicion.previewLimiter(); !live.allow(u.ID.String()) {
		fail(http.StatusTooManyRequests, overRate(w, r, live, u.ID.String(), previewTries)+" Tu texto no se pierde.")
		return
	}
	f := readEditForm(r)
	rel, err := checkEditPath(f.Path)
	if err != nil || previewKind(rel) == "" {
		fail(http.StatusUnprocessableEntity, previewKindsMsg)
		return
	}
	if f.Base == 0 {
		fail(http.StatusUnprocessableEntity, "Falta el @N con el que abriste el archivo: vuelve a abrirlo.")
		return
	}
	html, problem := renderPreview(r.Context(), ref.Base(), f.Base, rel, f.Content)
	if problem != nil {
		fail(problem.Status, problem.Msg)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	html = s.markMissingImages(r.Context(), ref.Project, f.Base, codeLinks{Base: ref.Base()}.rawBase(f.Base), html)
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
	ctx, release, err := tope.Heavy.TryReserve(ctx, capped(cellsMemory))
	if err != nil {
		return "Sin comparación por celdas: el servidor está ocupado. Abajo está la de líneas."
	}
	defer release()
	res := celdas.Compare(ctx, orig, rel, before, after)
	return res.Text()
}
