package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/espacio"
	"jighub/internal/gallery"
	"jighub/internal/idioma"
	"jighub/internal/imaging"
	"jighub/internal/imgproxy"
	"jighub/internal/jigd"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// La imagen del proyecto, o portada (internal/gallery): la ruta que la sirve y Ajustes → Presentación, donde quien mantiene
// sube la suya. Dónde más sale, en imagen_proyecto.go.

// coverBodyLimit deja pasar el formulario de la portada algo por encima del tope de la imagen (4 MB), para poder decir en la
// página que pesa demasiado en vez de cortar la petición en seco.
const coverBodyLimit = 10 << 20

func isCoverUpload(path string) bool { return strings.HasSuffix(path, "/ajustes"+gallery.CoverPath) }

func (s *Server) registerPortadas(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}"+gallery.CoverPath, s.project(s.projectCover))
	p.HandleFunc("POST /{org}/{proj}/ajustes"+gallery.CoverPath, s.project(s.coverUpload))
	p.HandleFunc("POST /{org}/{proj}/ajustes"+gallery.CoverPath+"/quitar", s.project(s.coverRemove))
	p.HandleFunc("POST /{org}/{proj}/ajustes"+gallery.CoverPath+"/tarjeta", s.project(s.cardChoice))
}

// projectCover sirve la portada subida y, sin ella, la imagen del README que está en el repositorio (solo la que anotó
// gallery.Refresh, en su @N). El permiso es el de leer el proyecto: lo comprueba s.project.
func (s *Server) projectCover(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, _ *store.User) {
	ctx := r.Context()
	cover, err := s.q.GetProjectCover(ctx, ref.Project.ID)
	switch {
	case err == nil:
		serveCover(w, r, cover.Mime, `"`+cover.Version+`"`, cover.Data)
		return
	case !errors.Is(err, pgx.ErrNoRows):
		s.coverFail(w, r, err)
		return
	}
	g, err := s.q.GetProjectGallery(ctx, ref.Project.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.coverFail(w, r, err)
		return
	}
	if g.Image == "" || strings.HasPrefix(g.Image, "https://") { // las de fuera van por el proxy de imágenes
		s.notFound(w, r)
		return
	}
	// El contenido de un @N no cambia: la etiqueta sale de la fila y una copia al día no vuelve a leer el repositorio.
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%s", ref.Project.ID, g.Tip, g.Image))
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	if r.Header.Get("If-None-Match") == etag {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", coverCache)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	b, _, err := s.jd.ReadFile(ctx, ref.Project.JigdProject, uint64(g.Tip), g.Image, gallery.MaxImageBytes)
	switch {
	case jigd.IsNotFound(err):
		s.notFound(w, r)
		return
	case err != nil:
		s.jigdFail(w, r, err)
		return
	}
	ct := imgproxy.Sniff(b)
	if ct == "" {
		s.notFound(w, r)
		return
	}
	serveCover(w, r, ct, etag, b)
}

const coverCache = "private, no-cache" // cada vista vuelve a pasar por el permiso; el ETag evita mandar la imagen otra vez

func serveCover(w http.ResponseWriter, r *http.Request, ctype, etag string, b []byte) {
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	// Aunque alguien abra la dirección directamente, un SVG del repositorio no ejecuta nada ni pide nada.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("Content-Disposition", `inline; filename="portada"`)
	h.Set("Cache-Control", coverCache)
	h.Set("ETag", etag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}

func (s *Server) coverFail(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "no se pudo leer la portada", "ruta", r.URL.Path, "error", err)
	s.fail(w, r, http.StatusServiceUnavailable, textos.ProyectoAjustesPortadaNoAbrir.T(r.Context()), textos.ProyectoAjustesPortadaNoLeida.T(r.Context()))
}

// coverState dice qué imagen se ve ahora en el inicio, para la vista previa de los ajustes.
func (s *Server) coverState(ctx context.Context, ref vbase.ProjectRef) (src, from string, uploaded bool, err error) {
	version, err := s.q.GetProjectCoverVersion(ctx, ref.Project.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, err
	}
	g, err := s.q.GetProjectGallery(ctx, ref.Project.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, err
	}
	src = gallery.ImageSrc(ref.Base(), version, g.Image, s.img.URL)
	switch {
	case version != "":
		from = textos.ProyectoAjustesPortadaSubida.T(ctx)
	case src != "":
		from = textos.ProyectoAjustesPortadaReadme.T(ctx)
	default:
		from = textos.ProyectoAjustesPortadaGenerada.T(ctx)
	}
	return src, from, version != "", nil
}

// shareState dice qué sale al compartir un proyecto público: la imagen subida, la portada del README o los datos. toggle es lo
// que se puede elegir en vez de eso: «datos», «readme» o nada.
func (s *Server) shareState(ctx context.Context, ref vbase.ProjectRef) (from, src, toggle string, err error) {
	if ref.Project.Visibility != authz.VisPublic {
		return "", "", "", nil
	}
	version, dataOnly, err := s.coverChoice(ctx, ref.Project.ID)
	if err != nil {
		return "", "", "", err
	}
	from = textos.TarjetaOrigenDatos.T(ctx)
	switch {
	case version != "":
		from = textos.TarjetaOrigenSubida.T(ctx)
	default:
		var rc readmeCover
		if st, err := s.loadStatus(ctx, ref.Project); err == nil {
			rc, _ = s.readmeCoverAt(ctx, ref.Project, st.Tip) // sin jig se enseñan los datos, como fuera
			version = strconv.FormatUint(st.Tip, 10)
		}
		switch {
		case rc.Hash != "" && dataOnly:
			toggle = "readme"
		case rc.Hash != "":
			from, toggle, version = textos.TarjetaOrigenReadme.T(ctx), "datos", rc.Hash
		}
	}
	return from, ref.Base() + "/tarjeta.png?v=" + url.QueryEscape(version+toggle), toggle, nil
}

// cardChoice guarda si al compartir sale la tarjeta de datos o la portada del README.
func (s *Server) cardChoice(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	actor, ok := s.coverEditor(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	query := `DELETE FROM project_card_data WHERE project_id = $1`
	if r.PostFormValue("tarjeta") == "datos" {
		query = `INSERT INTO project_card_data (project_id) VALUES ($1) ON CONFLICT DO NOTHING`
	}
	tag, err := s.pool.Exec(r.Context(), query, ref.Project.ID)
	if err == nil && tag.RowsAffected() > 0 {
		s.auditCover(r, ref, actor, "project.cover.set")
	}
	s.finish(w, r, ref.Base()+"/ajustes/presentacion", err, textos.TarjetaElegida.T(r.Context()))
}

// coverEditor exige lo mismo que cambiar la descripción y los temas: una persona que mantiene el proyecto.
func (s *Server) coverEditor(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (authz.Actor, bool) {
	c, ok := s.projectCaller(w, r, u)
	if !ok {
		return authz.Actor{}, false
	}
	if !s.authz.Can(r.Context(), c.Actor, authz.ProjectSettings, authz.ProjectRes(ref.Project)) || !c.Actor.IsHuman() {
		s.fail(w, r, http.StatusForbidden, textos.ProyectoAjustesPortadaPersona.T(r.Context()), textos.ProyectoAjustesPortadaAgentesNo.T(r.Context()))
		return authz.Actor{}, false
	}
	return c.Actor, true
}

func (s *Server) coverUpload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	actor, ok := s.coverEditor(w, r, ref, u)
	if !ok {
		return
	}
	to := ref.Base() + "/ajustes/presentacion"
	done, ok := s.receiveImage(w, r, to, coverBodyLimit)
	if !ok {
		return
	}
	defer done()
	// El sitio se aparta antes de leer la imagen (lo más que puede ocupar); al guardarse cuenta por su fila.
	release, err := s.space.Reserve(r.Context(), ref.Org.ID, gallery.MaxUploadBytes)
	if err != nil {
		_, _ = io.Copy(io.Discard, r.Body)
		s.finish(w, r, to, s.coverNoRoom(r, ref, u, err), "")
		return
	}
	defer release()
	if err := r.ParseMultipartForm(64 << 10); err != nil { // lo grande, a temporales: en memoria no se cobra
		msg := textos.ProyectoAjustesPortadaFormulario.T(r.Context())
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			msg = textos.ProyectoBaseAImgPesa.T(r.Context())
		}
		s.finish(w, r, to, errString(msg), "")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	f, _, err := r.FormFile("portada")
	if err != nil {
		s.finish(w, r, to, errString(textos.ProyectoBaseAImgElige.T(r.Context())), "")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, gallery.MaxUploadBytes+1))
	if err != nil {
		s.finish(w, r, to, errString(gallery.Mensaje(r.Context(), gallery.ErrBroken)), "")
		return
	}
	cover, err := gallery.PrepareCover(r.Context(), data)
	if err != nil {
		var bad imaging.Error
		if errors.As(err, &bad) {
			err = errString(gallery.Mensaje(r.Context(), bad))
		}
		s.finish(w, r, to, imageError(err), "")
		return
	}
	// Recibir y preparar la imagen pudo tardar: antes de publicarla se vuelve a mirar quién es, qué puede y si sigue abierto.
	now, logged := s.currentUser(r)
	if !logged {
		s.fail(w, r, http.StatusUnauthorized, textos.ProyectoAjustesPortadaNoGuardada.T(r.Context()), textos.ProyectoAjustesPortadaSesionCerrada.T(r.Context()))
		return
	}
	p, err := s.q.GetProjectByID(r.Context(), ref.Project.ID)
	if err != nil || p.ArchivedAt.Valid || !s.authz.Can(r.Context(), authz.ActorOf(now), authz.ProjectSettings, authz.ProjectRes(p)) {
		s.fail(w, r, http.StatusForbidden, textos.ProyectoAjustesPortadaNoGuardada.T(r.Context()), textos.ProyectoAjustesPortadaYaNoPuedes.T(r.Context()))
		return
	}
	err = s.q.UpsertProjectCover(r.Context(), store.UpsertProjectCoverParams{
		ProjectID: ref.Project.ID, Mime: gallery.CoverMIME, Data: cover.Data, Version: cover.Version, UploadedBy: &u.ID,
	})
	if err == nil {
		s.auditCover(r, ref, actor, "project.cover.set")
	}
	s.finish(w, r, to, err, textos.ProyectoAjustesPortadaGuardada.T(r.Context()))
}

// coverNoRoom cambia un rechazo por espacio por el texto que lo explica; lo demás vuelve igual.
func (s *Server) coverNoRoom(r *http.Request, ref vbase.ProjectRef, u *store.User, err error) error {
	var full *quota.Exceeded
	switch {
	case errors.As(err, &full):
		if why := s.space.ExplainIn(r.Context(), ref.Org.ID, u.ID, gallery.MaxUploadBytes); why != "" {
			return errString(why)
		}
		return errString(idioma.Mensaje(r.Context(), full))
	case errors.Is(err, espacio.ErrUnmeasured):
		return errString(idioma.Mensaje(r.Context(), espacio.ErrUnmeasured))
	}
	return err
}

func (s *Server) coverRemove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	actor, ok := s.coverEditor(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	n, err := s.q.DeleteProjectCover(r.Context(), ref.Project.ID)
	if err == nil && n > 0 {
		s.auditCover(r, ref, actor, "project.cover.remove")
	}
	s.finish(w, r, ref.Base()+"/ajustes/presentacion", err, textos.ProyectoAjustesPortadaQuitada.T(r.Context()))
}

func (s *Server) auditCover(r *http.Request, ref vbase.ProjectRef, actor authz.Actor, action string) {
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r)}.By(actor))
}
