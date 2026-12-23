package web

// La imagen propia de un proyecto (docs/diseno/imagen-del-proyecto.md) es la portada que se sube en Ajustes → Presentación
// (portadas.go). Aquí está dónde más sale: en la cabecera del proyecto y como tarjeta social de los públicos.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/gallery"
	"jighub/internal/imaging"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

// ownImageSrc es la dirección de la imagen subida, para la cabecera; «» si no subieron ninguna. La ruta a la que apunta vuelve a
// mirar el permiso.
func (s *Server) ownImageSrc(ctx context.Context, ref vbase.ProjectRef) string {
	version, err := s.q.GetProjectCoverVersion(ctx, ref.Project.ID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) { // sin ella la cabecera sale como siempre
			slog.ErrorContext(ctx, "no se pudo mirar la imagen del proyecto", "error", err)
		}
		return ""
	}
	return gallery.ImageSrc(ref.Base(), version, "", nil)
}

// ownCard sirve como tarjeta social la imagen subida. false: no hay ninguna y toca la generada. Quien llama ya comprobó que el
// proyecto es público; además tiene que poder leerlo alguien sin sesión, porque la respuesta se guarda en cachés compartidas.
func (s *Server) ownCard(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef) bool {
	ctx := r.Context()
	if !s.canView(ctx, ref.Project, nil) {
		return false
	}
	version, err := s.q.GetProjectCoverVersion(ctx, ref.Project.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false
	}
	if err != nil {
		s.logErr(r, err)
		http.Error(w, "no pudimos leer el proyecto", http.StatusInternalServerError)
		return true
	}
	etag := `"imagen-` + version + `"`
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "public, no-cache")
	if etagMatch(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	png, err := memo(s.cache, "tarjeta-imagen:"+ref.Project.ID.String()+":"+version, 10*time.Minute, func() ([]byte, error) {
		cover, err := s.q.GetProjectCover(ctx, ref.Project.ID)
		if err != nil {
			return nil, err
		}
		return gallery.SocialCard(ctx, cover.Data)
	})
	if err != nil {
		h.Del("ETag")
		h.Set("Cache-Control", "no-store")
		var full *tope.MemoryError
		if errors.Is(err, imaging.ErrBusy) || errors.As(err, &full) {
			h.Set("Retry-After", "10")
			http.Error(w, "hay otras imágenes en proceso", http.StatusServiceUnavailable)
			return true
		}
		s.logErr(r, err)
		http.Error(w, "no pudimos dibujar la tarjeta", http.StatusInternalServerError)
		return true
	}
	h.Set("Content-Type", "image/png")
	h.Set("Content-Length", strconv.Itoa(len(png)))
	_, _ = w.Write(png)
	return true
}
