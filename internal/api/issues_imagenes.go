package api

// Imágenes de los issues por la API (docs/diseno/IMAGENES-EN-ISSUES.md). Solo existen con JIGHUB_ISSUE_IMAGES: apagado, estas
// rutas no se registran. Subir pide lo mismo que comentar; los topes, la recodificación y el espacio son los de la web.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/gallery"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/subidas"
)

// IssueImageTools conecta la subida con el mismo camino que la web (topes y espacio). Se conecta con SetIssueImages porque
// los servicios nacen después que la API.
type IssueImageTools struct {
	// Add guarda sin publicar una imagen ya recodificada a cuenta de quien la sube.
	Add func(ctx context.Context, actor conv.Actor, project uuid.UUID, uploader store.User, pic gallery.Picture) (uuid.UUID, error)
}

// SetIssueImages registra las rutas de las imágenes de issues. SetIssues tiene que haberse llamado antes.
func (a *API) SetIssueImages(t IssueImageTools) {
	a.images = t
	b := "/api/v1/projects/{org}/{project}/issue-images"
	a.handle("POST "+b, a.need(a.issueImageUpload))
	a.handle("GET "+b+"/{id}", a.any(a.issueImageGet))
}

type issueImageIn struct {
	ContentBase64 string `json:"content_base64"`
}

type issueImageJSON struct {
	ID string `json:"id"`
	// Markdown es lo que se escribe en la descripción o en un comentario de un issue del proyecto para publicarla.
	Markdown string `json:"markdown"`
}

func (a *API) issueImageUpload(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	// Antes de recibir nada: quien no puede comentar no sube.
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	if !subidas.OnlyType(r, "application/json") {
		w.Header().Set("Connection", "close")
		fail(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Envía el cuerpo con Content-Type: application/json.")
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	// El mismo recibo que las imágenes de la wiki: ritmo, plazo, turno, 4 MB, píxeles antes de decodificar y recodificado.
	pic, _, good := a.wikiPicture(w, r)
	if !good {
		return
	}
	c, p, good = a.stillMay(w, r, c, p, authz.ProjectComment) // recibir y preparar pudo tardar
	if !good {
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	id, err := a.images.Add(r.Context(), c.convActor(), p.ID, u, pic)
	if errors.Is(err, conv.ErrImageRate) {
		w.Header().Set("Retry-After", "600")
		fail(w, http.StatusTooManyRequests, "rate_limited", "Ya subiste demasiadas imágenes en la última hora: espera un rato.")
		return
	}
	if err != nil {
		a.failIssueImage(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(issueImageJSON{ID: id.String(), Markdown: "![imagen](" + conv.IssueImagePath(id) + ")"})
}

func (a *API) failIssueImage(w http.ResponseWriter, err error) {
	var full *quota.Exceeded
	var ae *accounts.Error
	switch {
	case failLimit(w, err):
	case errors.As(err, &full):
		fail(w, http.StatusPaymentRequired, "quota_exceeded", full.Error())
	case errors.As(err, &ae):
		a.failAccounts(w, err)
	default:
		slog.Error("api: imágenes de issues", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación con la imagen.")
	}
}

// issueImageGet devuelve los bytes a quien puede leer el texto que la publicó; sin publicar, solo a quien la subió.
func (a *API) issueImageGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa imagen.")
		return
	}
	// Como al leer comentarios por la API: sin los permisos de quien modera sobre lo oculto.
	v := conv.Viewer{}
	if !c.actor.IsAnonymous() {
		v.UserID = &c.actor.ID
	}
	mime, data, err := a.iss.Conv.IssueImage(r.Context(), p.ID, id, v)
	if errors.Is(err, conv.ErrNotFound) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa imagen.")
		return
	}
	if err != nil {
		a.failIssueImage(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", mime)
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Disposition", "inline")
	_, _ = w.Write(data)
}
