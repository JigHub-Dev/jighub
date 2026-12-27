package web

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/avatar"
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// La foto de perfil: se sube, internal/avatar la recodifica y se sirve desde jighub por su huella (nunca de otro servidor).

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /avatar/{hash}", s.avatarImage(true))
		g.HandleFunc("GET /avatar/{hash}/p", s.avatarImage(false))
		g.HandleFunc("POST /ajustes/perfil/foto", s.acct(s.ownPhoto))
		g.HandleFunc("POST /ajustes/agentes/{handle}/foto", s.acct(s.agentPhoto))
		g.HandleFunc("POST /orgs/{org}/agentes/{handle}/foto", s.acct(s.agentPhoto))
	})
}

func (s *Server) avatarImage(large bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hash := r.PathValue("hash")
		if _, err := hex.DecodeString(hash); err != nil || len(hash) != 32 {
			http.NotFound(w, r)
			return
		}
		row, err := s.q.GetAvatar(r.Context(), hash)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		data, etag := row.Small, `"`+hash+`-p"`
		if large {
			data, etag = row.Large, `"`+hash+`"`
		}
		h := w.Header()
		// Poco rato y luego se vuelve a preguntar: una foto quitada, o de una cuenta cerrada, deja de verse.
		h.Set("Cache-Control", "public, max-age=600")
		h.Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		h.Set("Content-Type", row.ContentType)
		h.Set("Content-Length", strconv.Itoa(len(data)))
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		_, _ = w.Write(data)
	}
}

func (s *Server) ownPhoto(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	s.savePhoto(w, r, c, u, "/ajustes/perfil")
}

func (s *Server) agentPhoto(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok {
		return
	}
	s.savePhoto(w, r, c, a, base)
}

// photoBodyLimit es lo que cabe en el envío de una foto: la imagen y los campos del recorte.
const photoBodyLimit = avatar.MaxBytes + 64<<10

func isPhotoUpload(path string) bool {
	if path == "/ajustes/perfil/foto" {
		return true
	}
	if strings.HasPrefix(path, "/orgs/") && strings.HasSuffix(path, "/imagen") && strings.Count(path, "/") == 3 { // org_imagen.go
		return true
	}
	return (strings.HasPrefix(path, "/ajustes/agentes/") || strings.HasPrefix(path, "/orgs/")) && strings.Contains(path, "/agentes/") && strings.HasSuffix(path, "/foto")
}

// savePhoto recibe la imagen (o la orden de quitarla) de la cuenta who y vuelve a back.
func (s *Server) savePhoto(w http.ResponseWriter, r *http.Request, c accounts.Caller, who store.User, back string) {
	// Apagada, solo cabe el formulario de «Quitar foto».
	limit := int64(64 << 10)
	if s.cfg.PhotoUpload {
		limit = photoBodyLimit
	}
	done, ok := s.receiveImage(w, r, back, limit)
	if !ok {
		return
	}
	defer done()
	// Sin archivo (quitar) también vale un formulario corriente.
	if err := r.ParseMultipartForm(1 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		msg := textos.ComunidadGenteFormularioNoEntendido.T(r.Context())
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			msg = idioma.Mensaje(r.Context(), avatar.ErrSize)
			if !s.cfg.PhotoUpload {
				msg = textos.ComunidadGenteFotoApagada.T(r.Context())
			}
		}
		s.finish(w, r, back, errString(msg), "")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	if r.PostFormValue("accion") == "quitar" {
		s.photoDone(w, r, back, s.accounts.SetPhoto(r.Context(), c, who, nil), textos.ComunidadGenteFotoQuitada.T(r.Context()))
		return
	}
	if !s.cfg.PhotoUpload {
		s.finish(w, r, back, errString(textos.ComunidadGenteFotoApagada.T(r.Context())), "")
		return
	}
	f, _, err := r.FormFile("foto")
	if err != nil {
		s.finish(w, r, back, errString(textos.ComunidadGenteFotoElige.T(r.Context())), "")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, avatar.MaxBytes+1))
	if err != nil {
		s.finish(w, r, back, errString(idioma.Mensaje(r.Context(), avatar.ErrBroken)), "")
		return
	}
	num := func(k string) int { n, _ := strconv.Atoi(r.PostFormValue(k)); return n }
	p, err := avatar.Process(r.Context(), data, avatar.Crop{X: num("x"), Y: num("y"), Size: num("lado")})
	if err != nil {
		s.finish(w, r, back, photoError(r.Context(), err), "")
		return
	}
	if err := s.photoRoom(r.Context(), who, int64(len(p.Large)+len(p.Small))); err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	s.photoDone(w, r, back, s.accounts.SetPhoto(r.Context(), c, who, &p), textos.ComunidadGenteFotoGuardada.T(r.Context()))
}

// photoError es imageError con los errores de avatar en el idioma de quien sube.
func photoError(ctx context.Context, err error) error {
	for _, own := range []error{avatar.ErrSize, avatar.ErrType, avatar.ErrPixels, avatar.ErrBroken} {
		if errors.Is(err, own) {
			return errString(idioma.Mensaje(ctx, own))
		}
	}
	return imageError(err)
}

// photoRoom mira, antes de escribirla, que la foto quepa en el espacio de quien la paga: la persona, o quien responde por el
// agente. Es una por cuenta y ya recodificada, así que no hace falta apartarle sitio.
func (s *Server) photoRoom(ctx context.Context, who store.User, size int64) error {
	if !s.space.Enforced() {
		return nil
	}
	owner, err := s.payerOf(ctx, who)
	if err != nil {
		return err
	}
	_, err = s.space.Balance(ctx, owner, size, nil)
	var full *quota.Exceeded
	if errors.As(err, &full) && full.Installation {
		return errString(textos.ComunidadGenteFotoNoGuardada.T(ctx, idioma.Mensaje(ctx, full)))
	}
	if errors.As(err, &full) {
		return errString(textos.ComunidadGenteFotoSinEspacio.T(ctx))
	}
	return err
}

func (s *Server) photoDone(w http.ResponseWriter, r *http.Request, back string, err error, ok string) {
	if err == nil {
		s.photos.drop()
	}
	s.finish(w, r, back, err, ok)
}

// photoIndex es qué cuentas tienen foto. Los avatares salen por toda la web y solo conocen el nombre: se lee de una vez y se
// guarda unos segundos (quien cambia la suya la ve al momento; en otra réplica, al vencer).
type photoIndex struct {
	mu   sync.Mutex
	At   time.Time `json:"-"`
	byID map[string]ui.Foto
}

const photoTTL = 30 * time.Second

func (p *photoIndex) drop() {
	p.mu.Lock()
	p.At = time.Time{}
	p.mu.Unlock()
}

func (s *Server) photosNow(ctx context.Context) map[string]ui.Foto {
	p := &s.photos
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byID != nil && time.Since(p.At) < photoTTL {
		return p.byID
	}
	rows, err := s.q.ListAvatarRefs(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "no se pudo leer quién tiene foto", "error", err)
		return p.byID // sin ellas salen las iniciales
	}
	m := make(map[string]ui.Foto, len(rows))
	for _, r := range rows {
		m[strings.ToLower(r.Handle)] = ui.Foto{Hash: r.Hash, Agente: r.Kind == "agent"}
	}
	p.byID, p.At = m, time.Now()
	return m
}

// withPhotos deja a las plantillas y a las respuestas en JSON saber quién tiene foto. No consulta nada si nadie pregunta.
func (s *Server) withPhotos(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), vbase.PhotoUploadKey{}, s.cfg.PhotoUpload)
		ctx = context.WithValue(ctx, vbase.IssueImagesKey{}, s.cfg.IssueImages)
		var m map[string]ui.Foto
		var once, orgOnce sync.Once
		var orgs map[string]string
		ctx = ui.ConFotosOrg(ctx, func(slug string) string {
			orgOnce.Do(func() {
				var err error
				if orgs, err = s.com.OrgImageHashes(r.Context()); err != nil {
					slog.ErrorContext(r.Context(), "no se pudo leer qué organizaciones tienen imagen", "error", err)
				}
			})
			return orgs[slug]
		})
		next.ServeHTTP(w, r.WithContext(ui.ConFotos(ctx, func(handle string) ui.Foto {
			once.Do(func() { m = s.photosNow(ctx) })
			return m[strings.ToLower(handle)]
		})))
	})
}

func profileInput(r *http.Request, nameField string) accounts.ProfileInput {
	return accounts.ProfileInput{DisplayName: formVal(r, nameField), Bio: formVal(r, "bio"), Company: formVal(r, "organizacion"), Location: formVal(r, "lugar")}
}
