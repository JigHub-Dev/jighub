package vcodigo

import (
	"context"
	"errors"
	"jighub/internal/geojson"
	"jighub/internal/marcado"
	"jighub/internal/md"
	"jighub/internal/notebook"
	"jighub/internal/tabular"
	"jighub/internal/web/vistas/vbase"
	"net/http"
	"path"
	"strings"
)

const (
	maxPreviewBytes = 512 << 10 // lo mismo que lee la portada de un proyecto para pintar su README
	EditPreviewMax  = 600       // vistas previas en vivo por persona en la ventana: una por segundo de escritura

	PreviewKindsMsg = "La vista previa es para Markdown, CSV, TSV, GeoJSON y cuadernos .ipynb con una ruta válida."
)

// previewKind dice qué vista previa tiene una ruta: «md», «tabla», «mapa», «cuaderno» o «» (ninguna).
// web/src/islands/edicion.js (claseVista) repite esta regla.
func PreviewKind(rel string) string {
	if vbase.IsMarkdown(rel) || vbase.IsMarkup(rel) {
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
func RenderPreview(ctx context.Context, refBase string, tx uint64, rel, content string) (string, *EditErr) {
	if len(content) > maxPreviewBytes {
		return "", &EditErr{Msg: "El archivo pasa de 512 KiB: es demasiado grande para la vista previa.", Status: http.StatusRequestEntityTooLarge}
	}
	cannot := func(msg string) (string, *EditErr) {
		return "", &EditErr{Msg: msg, Status: http.StatusUnprocessableEntity}
	}
	kind := PreviewKind(rel)
	if kind != "md" && strings.TrimSpace(content) == "" {
		return "", nil
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	l := vbase.CodeLinks{Base: refBase}
	fv := vbase.FileVM{Name: path.Base(rel), Path: rel, L: l, Size: int64(len(content))}
	var out strings.Builder
	switch kind {
	case "md":
		source, convert := []byte(content), marcado.Converter(rel)
		if convert != nil {
			source = convert(source)
		}
		html, err := md.RenderReadme(source, md.HTMLOptions{Ctx: ctx, Dir: dir, FileBase: l.FileBase(tx), RawBase: l.RawBase(tx), FrontMatter: convert == nil})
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
			return cannot("Todavía no se puede leer como tabla: " + CapitalizeEnd(err.Error()))
		}
		fv.V.ID = "ed-vista-tabla"
		tv := TablePage(&fv, &TableData{T: t}, 1)
		if tv.Pages > 1 { // sin páginas: la vista previa enseña la primera y dice cuántas filas hay
			tv.Pages, tv.Next = 1, ""
		}
		fv.V.Table = tv
		if err := vbase.TableView(fv).Render(ctx, &out); err != nil {
			return cannot("No pude preparar la vista previa de esta tabla.")
		}
	case "mapa":
		m, err := geojson.Parse([]byte(content))
		if err != nil {
			return cannot("Todavía no se puede dibujar: " + CapitalizeEnd(err.Error()))
		}
		fv.V.ID, fv.V.Geo = "ed-vista-mapa", m
		if err := vbase.MapView(fv).Render(ctx, &out); err != nil {
			return cannot("No pude preparar la vista previa de este mapa.")
		}
	case "cuaderno":
		parsed, err := notebook.Parse([]byte(content))
		if err != nil {
			return cannot("Todavía no se puede pintar como cuaderno: " + CapitalizeEnd(err.Error()))
		}
		nb := BuildNotebook(ctx, parsed, md.Options{Dir: dir, FileBase: l.FileBase(tx), RawBase: l.RawBase(tx)})
		if nb.HasHTML { // el aviso del visor manda a «Código», que aquí sería el archivo sin estos cambios
			nb.HasHTML = false
			nb.Notice = strings.TrimSpace(nb.Notice + " Las salidas HTML no se muestran: jighub no ejecuta ni inserta HTML de un cuaderno.")
		}
		fv.V.ID, fv.V.NB = "ed-vista-cuaderno", nb
		if err := vbase.NotebookView(fv).Render(ctx, &out); err != nil {
			return cannot("No pude preparar la vista previa de este cuaderno.")
		}
	default:
		return cannot(PreviewKindsMsg)
	}
	return out.String(), nil
}
