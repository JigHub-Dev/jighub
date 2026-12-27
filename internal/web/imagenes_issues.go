package web

// Imágenes pegadas, arrastradas o elegidas en la descripción y los comentarios de issues (docs/diseno/IMAGENES-EN-ISSUES.md).
// La subida solo existe con JIGHUB_ISSUE_IMAGES. Cada imagen se sirve comprobando en cada petición que quien mira puede leer
// el texto que la publicó.

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/espacio"
	"jighub/internal/gallery"
	"jighub/internal/idioma"
	"jighub/internal/imaging"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

func isIssueImageUpload(path string) bool { return strings.HasSuffix(path, "/issues/-/imagenes") }

// routesIssueImages: apagado el interruptor no hay ruta de subida. Lo que ya se subió se sigue viendo con sus permisos.
func (s *Server) routesIssueImages(p *http.ServeMux) {
	b := "/{org}/{proj}/issues/-"
	p.HandleFunc("GET "+b+"/imagen/{id}", s.project(s.issueImage))
	// Los archivos copiados del origen: también con token, para que un agente o jh los puedan bajar.
	p.HandleFunc("GET "+b+"/archivo/{id}", sinCopia(s.projectBearer(s.issueFile)))
	// Lo mismo desde la página de una discusión: su texto nombra `-/imagen/{id}` con la ruta relativa, que así sigue valiendo
	// si se traslada a otro proyecto. Se apagan con las discusiones (internal/secciones).
	d := "/{org}/{proj}/discusiones/-"
	p.HandleFunc("GET "+d+"/imagen/{id}", s.project(s.issueImage))
	p.HandleFunc("GET "+d+"/archivo/{id}", sinCopia(s.projectBearer(s.issueFile)))
	// Y desde un cambio: conv escribe aquí la ruta de las de sus comentarios. No depende de la sección de issues.
	p.HandleFunc("GET /{org}/{proj}/cambio/-/imagen/{id}", s.project(s.issueImage))
	p.HandleFunc("GET /{org}/{proj}/cambio/-/archivo/{id}", sinCopia(s.projectBearer(s.issueFile)))
	if s.cfg.IssueImages {
		p.HandleFunc("POST "+b+"/imagenes", s.project(s.issueImageUpload))
	}
}

// issueImageTools conecta la subida por la API con el mismo camino que la web.
func (s *Server) issueImageTools() api.IssueImageTools {
	return api.IssueImageTools{Add: s.addIssueImage}
}

// issueImage sirve una imagen a quien puede leer el comentario que la lleva; a los demás, como si no existiera.
func (s *Server) issueImage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	v := s.viewerOf(ctx, ref, u, s.can(ctx, u, authz.ProjectSettings, ref))
	v.SinIssues = secciones.Off(ref.Project, secciones.Issues)
	mime, data, err := s.conv.IssueImage(ctx, ref.Project.ID, id, v)
	if errors.Is(err, conv.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerImagen.T(r.Context()), textos.IssuesNVuelveSegundos.T(r.Context()))
		return
	}
	h := w.Header()
	h.Set("Content-Type", mime)
	// Ni cachés compartidas ni copia en el navegador: el permiso se mira cada vez.
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Disposition", "inline")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write(data)
}

// issueFile entrega un adjunto copiado del origen, con la regla de issueImage. Venga como venga, es una descarga: nada de lo
// que se copia de fuera se interpreta en este dominio.
func (s *Server) issueFile(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	v := s.viewerOf(ctx, ref, u, s.can(ctx, u, authz.ProjectSettings, ref))
	v.SinIssues = secciones.Off(ref.Project, secciones.Issues)
	name, data, err := s.conv.IssueFile(ctx, ref.Project.ID, id, v)
	if errors.Is(err, conv.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerArchivo.T(r.Context()), textos.IssuesNVuelveSegundos.T(r.Context()))
		return
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": name})
	if disposition == "" {
		disposition = "attachment"
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", disposition)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write(data)
}

// issueImageUpload recibe una imagen, la recodifica y la guarda sin publicar. Responde en JSON con lo que hay que escribir en
// el texto.
func (s *Server) issueImageUpload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, up *store.User) {
	r, ok := s.mayWrite(w, r, ref, up, authz.ProjectComment)
	if !ok {
		return
	}
	ctx, u := r.Context(), *up
	refuse := func(status int, msg string) { s.writeJSON(w, status, map[string]string{"error": msg}) }
	done, ok := s.receiveImage(w, r, ref.Base()+"/issues", coverBodyLimit)
	if !ok {
		return
	}
	defer done()
	if err := r.ParseMultipartForm(64 << 10); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			refuse(http.StatusRequestEntityTooLarge, idioma.Mensaje(ctx, gallery.ErrTooBig))
			return
		}
		refuse(http.StatusBadRequest, textos.IssuesNNoEntendimosEnvio.T(ctx))
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	f, _, err := r.FormFile("imagen")
	if err != nil {
		refuse(http.StatusBadRequest, idioma.Mensaje(ctx, gallery.ErrEmpty))
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, gallery.MaxUploadBytes+1))
	if err != nil {
		refuse(http.StatusBadRequest, idioma.Mensaje(ctx, gallery.ErrBroken))
		return
	}
	// Mira las dimensiones antes de decodificar, con el turno y la memoria apartada de las demás imágenes; el resultado no
	// lleva metadatos.
	pic, err := gallery.PreparePicture(ctx, data)
	if err != nil {
		var bad imaging.Error
		var busy *tope.MemoryError
		switch {
		case errors.As(err, &bad):
			refuse(http.StatusUnprocessableEntity, idioma.Mensaje(ctx, bad))
		case errors.As(err, &busy):
			refuse(http.StatusServiceUnavailable, busy.UserMessageIn(r.Context()))
		default:
			s.logErr(r, err)
			refuse(http.StatusInternalServerError, textos.IssuesNNoPreparar.T(ctx))
		}
		return
	}
	// Recibir y preparar pudo tardar.
	if !s.can(ctx, up, authz.ProjectComment, ref) {
		refuse(http.StatusForbidden, textos.IssuesNSinPermiso.T(ctx))
		return
	}
	id, err := s.addIssueImage(ctx, convActor(u), ref.Project.ID, u, pic)
	var full *quota.Exceeded
	switch {
	case errors.Is(err, conv.ErrImageRate):
		w.Header().Set("Retry-After", "600")
		refuse(http.StatusTooManyRequests, vbase.Capitalize(idioma.Mensaje(ctx, err))+".")
	case errors.As(err, &full) && full.Installation:
		refuse(http.StatusPaymentRequired, vbase.Capitalize(idioma.Mensaje(ctx, full))+".")
	case errors.As(err, &full):
		refuse(http.StatusPaymentRequired, textos.IssuesNSinEspacio.T(ctx))
	case err != nil:
		if s.overLimit(w, r, err) {
			return
		}
		s.logErr(r, err)
		refuse(http.StatusInternalServerError, textos.IssuesNNoGuardarImagen.T(ctx))
	default:
		s.writeJSON(w, http.StatusOK, map[string]string{"markdown": "![imagen](" + conv.IssueImagePath(id) + ")"})
	}
}

// addIssueImage guarda pic a cuenta de quien la sube (no del dueño del proyecto), comprobando antes que le quepa.
func (s *Server) addIssueImage(ctx context.Context, actor conv.Actor, project uuid.UUID, u store.User, pic gallery.Picture) (id uuid.UUID, err error) {
	// Cuenta para el ritmo como cualquier escritura.
	if err := s.conv.Charge(ctx, actor, project, 0); err != nil {
		return id, err
	}
	insert := func(ctx context.Context, q store.Querier) (err error) {
		id, err = conv.AddIssueImage(ctx, q, project, u.ID, pic.MIME, pic.Data)
		return err
	}
	if !s.space.Enforced() {
		return id, insert(rls.Maintenance(ctx, "imágenes en issues: el tope por hora suma lo que la persona subió en cualquier organización"), s.q)
	}
	owner, err := s.payerOf(ctx, u)
	if err != nil {
		return id, err
	}
	_, err = s.space.Balance(ctx, owner, int64(len(pic.Data)), insert)
	return id, err
}

// payerOf es de quién es el espacio de lo que sube who: la persona, o quien responde por el agente.
func (s *Server) payerOf(ctx context.Context, who store.User) (espacio.Owner, error) {
	switch {
	case who.ResponsibleUserID != nil:
		return espacio.Person(*who.ResponsibleUserID), nil
	case who.ResponsibleOrgID != nil:
		return s.space.OwnerOf(ctx, *who.ResponsibleOrgID)
	}
	return espacio.Person(who.ID), nil
}

// commentDropImages: quien modera quita para siempre las imágenes de un comentario o descripción de issue o de cambio.
func (s *Server) commentDropImages(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	c, ok := s.commentOf(r, ref)
	if !ok || c.SubjectKind != "issue" && c.SubjectKind != "land" {
		s.notFound(w, r)
		return
	}
	if !s.canModerate(ctx, &u, ref) {
		s.deny(w, r, ref)
		return
	}
	n, err := s.conv.DropImages(ctx, ref.Project.ID, c.ID)
	if err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	if n > 0 {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.comment.images", ResourceKind: "comment", ResourceID: c.ID.String(),
			Detail: map[string]any{"imagenes": n, "sujeto": c.SubjectKind + ":" + c.SubjectKey}, IP: clientIP(r)}.By(authz.ActorOf(u)))
		s.avisoSet(w, "ok", textos.IssuesNImagenesQuitadas.T(ctx))
	} else {
		s.avisoSet(w, "aviso", textos.IssuesNSinImagenesGuardadas.T(ctx))
	}
	s.done(w, r, ref, "", "c-"+c.ID.String())
}
