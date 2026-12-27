package web

// La imagen de una organización: se sirve a quien ve la organización y la cambia un dueño (internal/avatar la recodifica).

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/avatar"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/imagen", s.orgImageServe)
		g.HandleFunc("POST /orgs/{org}/imagen", s.acct(s.orgImageSave))
	})
}

func (s *Server) orgImageServe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var viewer *store.User
	if u, logged := s.currentUser(r); logged {
		viewer = &u
	}
	if !s.orgShown(ctx, org, viewer) {
		http.NotFound(w, r)
		return
	}
	hash, contentType, data, err := s.com.OrgImage(ctx, org.ID)
	if err != nil || data == nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	etag := `"` + hash + `"`
	cache := "public, max-age=600"
	if org.Private {
		cache = "private, max-age=600"
	}
	h.Set("Cache-Control", cache)
	h.Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write(data)
}

// orgImageURL es la dirección de la imagen puesta; vacía si no hay. La marca hace que un cambio se vea enseguida.
func (s *Server) orgImageURL(ctx context.Context, org store.Organization) string {
	hash, err := s.com.OrgImageHash(ctx, org.ID)
	if err != nil || hash == "" {
		return ""
	}
	return "/orgs/" + org.Slug + "/imagen?v=" + hash
}

func (s *Server) orgImageSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	back := "/orgs/" + org.Slug + "/presentacion"
	if !s.authz.Can(r.Context(), c.Actor, authz.OrgProfile, authz.OrgRes(org.ID)) {
		s.fail(w, r, http.StatusForbidden, textos.OrgGSoloDuenosEditan.T(r.Context()), textos.OrgGImagenLaCambian.T(r.Context()))
		return
	}
	limit := int64(64 << 10)
	if s.cfg.PhotoUpload {
		limit = photoBodyLimit
	}
	done, ok := s.receiveImage(w, r, back, limit)
	if !ok {
		return
	}
	defer done()
	if err := r.ParseMultipartForm(1 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		s.finish(w, r, back, imageError(avatar.ErrSize), "")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	var photo *avatar.Photo
	msg := textos.OrgGImagenQuitada.T(r.Context())
	if r.PostFormValue("accion") != "quitar" {
		if !s.cfg.PhotoUpload {
			s.finish(w, r, back, comTextErr{errString(vbase.PhotoUploadOff), textos.ComunidadGenteFotoApagada}, "")
			return
		}
		f, _, err := r.FormFile("imagen")
		if err != nil {
			s.finish(w, r, back, comTextErr{errString(textos.OrgGEligeImagen.En(idioma.ES)), textos.OrgGEligeImagen}, "")
			return
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, avatar.MaxBytes+1))
		if err != nil {
			s.finish(w, r, back, imageError(avatar.ErrBroken), "")
			return
		}
		p, err := avatar.Process(r.Context(), data, avatar.Crop{})
		if err != nil {
			s.finish(w, r, back, imageError(err), "")
			return
		}
		photo, msg = &p, textos.OrgGImagenGuardada.T(r.Context())
	}
	if err := s.com.SetOrgImage(r.Context(), org.ID, photo); err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	s.audit.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: audit.OrgPageUpdated, ResourceKind: "org", ResourceID: org.Slug,
		IP: clientIP(r), Detail: map[string]any{"imagen": photo != nil}}.By(authz.ActorOf(u)))
	s.finish(w, r, back, nil, msg)
}
