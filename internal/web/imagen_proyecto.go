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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/gallery"
	"jighub/internal/imaging"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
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

// coverChoice dice, en una sola ida, la versión de la imagen subida («» si no hay) y si el dueño prefiere la tarjeta de datos a
// la portada de su README.
func (s *Server) coverChoice(ctx context.Context, project uuid.UUID) (version string, dataOnly bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT coalesce((SELECT version FROM project_covers WHERE project_id = $1), ''),
		EXISTS (SELECT 1 FROM project_card_data WHERE project_id = $1)`, project).Scan(&version, &dataOnly)
	return version, dataOnly, err
}

// readmeCover es la portada del README: el archivo, su huella y su texto alternativo. Hash vacío: no hay ninguna.
type readmeCover struct{ Path, Hash, Alt string }

// readmeCoverAt la busca en @tx leyendo como quien no tiene cuenta: lo que un visitante no puede leer no sale. Se decide una
// vez por @N, y cada imagen se mide una vez por su huella, las dos en la memoria con tope del proceso.
func (s *Server) readmeCoverAt(ctx context.Context, p store.Project, tx uint64) (readmeCover, error) {
	if tx == 0 || s.jd == nil {
		return readmeCover{}, nil
	}
	ctx = anonymous(ctx)
	return memo(s.cache, "portada-readme:"+s.ambito(ctx, p)+":"+strconv.FormatUint(tx, 10), forever, func() (readmeCover, error) {
		var none readmeCover
		root, err := s.treeMemo(ctx, p, tx, "")
		if err != nil {
			return none, err
		}
		name := readmeName(root)
		if name == "" || plainReadme(name) {
			return none, nil
		}
		info, err := s.catMemo(ctx, p, tx, name)
		if err != nil || info.Size > 512<<10 {
			return none, err
		}
		src, _, err := s.readMemo(ctx, p, tx, name, 512<<10, info.Hash, info.Size)
		if err != nil {
			return none, err
		}
		leads, err := gallery.Leads(ctx, src)
		if err != nil {
			return none, err
		}
		for _, l := range leads {
			info, err := s.catMemo(ctx, p, tx, l.Path)
			if jigd.IsNotFound(err) || jigd.IsUnsupportedFile(err) {
				continue
			}
			if err != nil {
				return none, err
			}
			if info.Kind != "file" || info.Target != "" || info.Hash == "" || info.Size > gallery.MaxImageBytes {
				continue
			}
			fits, err := memo(s.cache, "portada-medida:"+s.llave(ctx, p)+":"+info.Hash, forever, func() (bool, error) {
				b, _, err := s.jd.ReadFile(ctx, p.JigdProject, tx, l.Path, gallery.MaxImageBytes)
				return err == nil && gallery.HeroFits(b), err
			})
			if err != nil {
				return none, err
			}
			if fits {
				return readmeCover{Path: l.Path, Hash: info.Hash, Alt: l.Alt}, nil
			}
		}
		return none, nil
	})
}

// anonymous es ctx para leer de jig como quien no tiene cuenta, mire quien mire.
func anonymous(ctx context.Context) context.Context {
	return authz.WithActor(ctx, func() authz.Actor { return authz.Actor{} })
}

// ownCard sirve como tarjeta social la imagen subida. false: no hay ninguna. Quien llama ya comprobó que el proyecto es
// público; además tiene que poder leerlo alguien sin sesión, porque la respuesta se guarda en cachés compartidas.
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
		http.Error(w, textos.ErrorWebNoProyecto.T(r.Context()), http.StatusInternalServerError)
		return true
	}
	s.pictureCard(w, r, `"imagen-`+version+`"`, ref.Project.ID.String()+":"+version, func() ([]byte, error) {
		cover, err := s.q.GetProjectCover(ctx, ref.Project.ID)
		return cover.Data, err
	})
	return true
}

// readmeCard sirve la portada del README. false: no hay, el dueño prefiere los datos o no se pudo leer; toca la generada.
func (s *Server) readmeCard(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef) bool {
	ctx := anonymous(r.Context())
	st, err := s.loadStatus(ctx, ref.Project)
	if err != nil {
		s.logErr(r, err)
		return false
	}
	cover, err := s.readmeCoverAt(ctx, ref.Project, st.Tip)
	if err != nil {
		s.logErr(r, err)
		return false
	}
	if cover.Hash == "" {
		return false
	}
	if _, dataOnly, err := s.coverChoice(ctx, ref.Project.ID); err != nil || dataOnly {
		if err != nil {
			s.logErr(r, err)
		}
		return false
	}
	s.pictureCard(w, r, `"readme-`+cover.Hash+`"`, ref.Project.ID.String()+":"+cover.Hash, func() ([]byte, error) {
		b, _, err := s.jd.ReadFile(ctx, ref.Project.JigdProject, st.Tip, cover.Path, gallery.MaxImageBytes)
		return b, err
	})
	return true
}

// pictureCard responde con la tarjeta compuesta de una imagen: 304 si el ETag coincide; si no, el PNG, dibujado una vez.
func (s *Server) pictureCard(w http.ResponseWriter, r *http.Request, etag, key string, load func() ([]byte, error)) {
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "public, no-cache")
	if etagMatch(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	png, err := memo(s.cache, "tarjeta-imagen:"+key, 10*time.Minute, func() ([]byte, error) {
		data, err := load()
		if err != nil {
			return nil, err
		}
		return gallery.SocialCard(r.Context(), data)
	})
	if err != nil {
		h.Del("ETag")
		h.Set("Cache-Control", "no-store")
		var full *tope.MemoryError
		if errors.Is(err, imaging.ErrBusy) || errors.As(err, &full) {
			h.Set("Retry-After", "10")
			http.Error(w, textos.ErrorWebOtrasImagenes.T(r.Context()), http.StatusServiceUnavailable)
			return
		}
		s.logErr(r, err)
		http.Error(w, textos.ErrorWebNoTarjeta.T(r.Context()), http.StatusInternalServerError)
		return
	}
	h.Set("Content-Type", "image/png")
	h.Set("Content-Length", strconv.Itoa(len(png)))
	_, _ = w.Write(png)
}
