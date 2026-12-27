package web

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/junit"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Ver sin descargar lo que dejó una ejecución: un texto, una imagen o un informe de pruebas. El archivo es de cualquiera: el
// texto sale escapado y la imagen con tipo fijo, nosniff y sandbox.

var peekImages = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// peekFile dice qué hay en los primeros bytes de un archivo.
func peekFile(data []byte, size int64) (vm vcodigo.PeekVM, image string) {
	return peekFileIn(idioma.Con(context.Background(), string(idioma.ES)), data, size)
}

// peekFileIn es peekFile en el idioma de ctx.
func peekFileIn(ctx context.Context, data []byte, size int64) (vm vcodigo.PeekVM, image string) {
	if kind := http.DetectContentType(data); peekImages[kind] {
		if size > vcodigo.MaxPeekImage {
			vm.Reason = textos.ProyectoAjustesEjImagenGrande.T(ctx)
			return vm, ""
		}
		return vm, kind
	}
	switch {
	case size > vcodigo.MaxPeekText:
		vm.Reason = textos.ProyectoAjustesEjArchivoGrande.T(ctx)
	case bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data):
		vm.Reason = textos.ProyectoAjustesEjNoVisible.T(ctx)
	default:
		if r, ok := junit.Parse(data); ok {
			vm.Report = &r
			return vm, ""
		}
		if vm.SARIF = peekSARIF(data); vm.SARIF != nil {
			return vm, ""
		}
		vm.Coverage = peekCoverage(data) // y debajo, el texto
		vm.Text = vcodigo.LogNumberedIn(ctx, vcodigo.LogHTMLIn(ctx, string(data)), false)
	}
	return vm, ""
}

// taskRunPeek es .../archivos/{file}/ver y, con la imagen, .../archivos/{file}/imagen.
func (s *Server) taskRunPeek(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if _, ok := s.taskMember(w, r, ref, u); !ok {
		return
	}
	run, ok := s.taskRunOf(w, r, ref)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("file"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	f, row, err := s.TaskRuns().OpenFile(ctx, ref.Project, run, id)
	if err != nil {
		if !isUserFacing(err) {
			slog.ErrorContext(ctx, "tareas: no se pudo abrir un archivo", "ejecución", run.ID, "error", err)
		}
		s.notFound(w, r)
		return
	}
	defer f.Close()
	raw := strings.HasSuffix(r.URL.Path, "/imagen")
	limit := int64(vcodigo.MaxPeekText + 1)
	format := vcodigo.ArchiveFormat(row.Path)
	if format != "" && row.Size <= vbase.MaxArchiveBytes {
		limit = vbase.MaxArchiveBytes
	}
	if raw {
		limit = 512 // basta para el tipo; el resto lo sirve ServeContent
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		slog.WarnContext(ctx, "tareas: no se pudo leer un archivo", "ejecución", run.ID, "error", err)
		s.notFound(w, r)
		return
	}
	vm, image := peekFileIn(ctx, data, row.Size)
	if format != "" && row.Size <= vbase.MaxArchiveBytes {
		if list, err := listArchive(ctx, format, data); err == nil {
			vm, image = vcodigo.PeekVM{Archive: list}, ""
		}
	}
	if !raw && vm.Text != "" && md.IsFile(row.Path) {
		if html, err := md.RenderReadme(data, md.HTMLOptions{Ctx: ctx}); err == nil {
			vm.Markdown = html
		}
	}
	if !raw && vm.Text != "" && strings.EqualFold(path.Ext(row.Path), ".json") {
		// Solo si sale entero: el visor recortado enlaza al crudo del código, que aquí no existe.
		if v, err := buildJSON(ctx, row.Path, data); err == nil && v.Shown == v.Total {
			view := &vbase.FileVM{Path: row.Path, Name: path.Base(row.Path), Size: row.Size, Kind: vbase.KindJSON}
			view.V.JSON = v
			vm.JSON = view
		}
	}
	if raw {
		if image == "" {
			s.notFound(w, r)
			return
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			s.notFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", image)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		http.ServeContent(w, r, "", row.CreatedAt.Time, f)
		return
	}
	at := ref.Base() + "/tareas/ejecuciones/" + run.ID.String()
	vm.Name, vm.Size = row.Path, idioma.Tamano(ctx, row.Size)
	vm.Back, vm.Download = at, at+"/archivos/"+row.ID.String()
	vm.Code = vbase.CodeLinks{Base: ref.Base(), Tx: uint64(run.Tx)}
	if image != "" {
		vm.Image = vm.Download + "/imagen"
	}
	vm.Page, err = s.dbPage(ctx, ref, u, "tareas", row.Path,
		vbase.Crumb{Label: textos.ProyectoAjustesTareas.T(ctx), Href: ref.Base() + "/tareas"}, vbase.Crumb{Label: run.Task, Href: at}, vbase.Crumb{Label: path.Base(row.Path)})
	if err != nil {
		slog.ErrorContext(ctx, "tareas: no se pudo abrir un archivo", "ejecución", run.ID, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesEjNoArchivo.T(ctx), textos.ProyectoAjustesFalloNuestro.T(ctx))
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.TaskRunPeekPage(vm))
}
