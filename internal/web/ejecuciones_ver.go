package web

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/junit"
	"jighub/internal/md"
	"jighub/internal/store"
)

// Ver sin descargar lo que dejó una ejecución: un texto, una imagen o un informe de pruebas. El archivo es de cualquiera: el
// texto sale escapado y la imagen con tipo fijo, nosniff y sandbox.

const (
	maxPeekText  = 1 << 20
	maxPeekImage = 10 << 20
)

var peekImages = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// canPeek dice si vale la pena ofrecer «Ver»: un texto pequeño, una imagen o un comprimido del que listar el contenido.
func canPeek(name string, size int64) bool {
	if archiveFormat(name) != "" {
		return size <= maxArchiveBytes
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return size <= maxPeekImage
	case ".gz", ".xz", ".zst", ".7z", ".exe", ".bin", ".so", ".dylib", ".wasm", ".pdf", ".mp4", ".webm":
		return false
	}
	return size <= maxPeekText
}

// PeekVM es la página de un archivo de una ejecución.
type PeekVM struct {
	Page           Page
	Name, Size     string
	Back, Download string
	Image          string // dirección de la imagen, si lo es
	Text           string // HTML del texto, ya escapado y numerado
	Report         *junit.Report
	SARIF          *PeekSARIF
	Coverage       *PeekCoverage
	Archive        *ArchiveVM // contenido de un zip o un tar
	Markdown       string     // un informe en markdown, ya pintado y saneado
	JSON           *FileVM    // un JSON formateado entero, con el visor del código
	Code           codeLinks  // para enlazar al código del @N de la ejecución
	Reason         string     // por qué no se ve
}

// peekFile dice qué hay en los primeros bytes de un archivo.
func peekFile(data []byte, size int64) (vm PeekVM, image string) {
	if kind := http.DetectContentType(data); peekImages[kind] {
		if size > maxPeekImage {
			vm.Reason = "La imagen es demasiado grande para verla aquí."
			return vm, ""
		}
		return vm, kind
	}
	switch {
	case size > maxPeekText:
		vm.Reason = "El archivo es demasiado grande para verlo aquí."
	case bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data):
		vm.Reason = "No es un texto ni una imagen que se pueda ver aquí."
	default:
		if r, ok := junit.Parse(data); ok {
			vm.Report = &r
			return vm, ""
		}
		if vm.SARIF = peekSARIF(data); vm.SARIF != nil {
			return vm, ""
		}
		vm.Coverage = peekCoverage(data) // y debajo, el texto
		vm.Text = logNumbered(logHTML(string(data)), false)
	}
	return vm, ""
}

// taskRunPeek es .../archivos/{file}/ver y, con la imagen, .../archivos/{file}/imagen.
func (s *Server) taskRunPeek(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
	limit := int64(maxPeekText + 1)
	format := archiveFormat(row.Path)
	if format != "" && row.Size <= maxArchiveBytes {
		limit = maxArchiveBytes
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
	vm, image := peekFile(data, row.Size)
	if format != "" && row.Size <= maxArchiveBytes {
		if list, err := listArchive(ctx, format, data); err == nil {
			vm, image = PeekVM{Archive: list}, ""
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
			view := &FileVM{Path: row.Path, Name: path.Base(row.Path), Size: row.Size, Kind: KindJSON}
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
	vm.Name, vm.Size = row.Path, humanSize(row.Size)
	vm.Back, vm.Download = at, at+"/archivos/"+row.ID.String()
	vm.Code = codeLinks{Base: ref.Base(), Tx: uint64(run.Tx)}
	if image != "" {
		vm.Image = vm.Download + "/imagen"
	}
	vm.Page, err = s.dbPage(ctx, ref, u, "tareas", row.Path,
		Crumb{Label: "Tareas", Href: ref.Base() + "/tareas"}, Crumb{Label: run.Task, Href: at}, Crumb{Label: path.Base(row.Path)})
	if err != nil {
		slog.ErrorContext(ctx, "tareas: no se pudo abrir un archivo", "ejecución", run.ID, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos abrir el archivo", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	s.render(w, r, http.StatusOK, taskRunPeekPage(vm))
}
