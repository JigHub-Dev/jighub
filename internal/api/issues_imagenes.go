package api

// Imágenes de los issues por la API (docs/diseno/IMAGENES-EN-ISSUES.md). Subir solo existe con JIGHUB_ISSUE_IMAGES: apagado,
// esa ruta no se registra. Leer lo ya guardado (imágenes y adjuntos copiados) no depende del interruptor, como en la web
// (issues.go). Subir pide lo mismo que comentar; los topes, la recodificación y el espacio son los de la web.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/gallery"
	"jighub/internal/quota"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/subidas"
)

// IssueImageTools conecta la subida con el mismo camino que la web (topes y espacio). Se conecta con SetIssueImages porque
// los servicios nacen después que la API.
type IssueImageTools struct {
	// Add guarda sin publicar una imagen ya recodificada a cuenta de quien la sube.
	Add func(ctx context.Context, actor conv.Actor, project uuid.UUID, uploader store.User, pic gallery.Picture) (uuid.UUID, error)
}

// SetNoIssueImages contesta la subida de imágenes en una instalación que no la tiene. No va en Routes: no sale en la
// especificación.
func (a *API) SetNoIssueImages() {
	a.mux.HandleFunc("POST /api/v1/projects/{org}/{project}/issue-images", a.need(func(w http.ResponseWriter, _ *http.Request, _ caller) {
		fail(w, http.StatusNotFound, "not_found", "Esta instalación no admite subir imágenes a los issues: las activa quien la administra, con JIGHUB_ISSUE_IMAGES.")
	}))
}

// SetIssueImages registra la subida de imágenes de issues. SetIssues tiene que haberse llamado antes.
func (a *API) SetIssueImages(t IssueImageTools) {
	a.images = t
	a.handle("POST /api/v1/projects/{org}/{project}/issue-images", a.need(a.issueImageUpload))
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
		failCap(w, http.StatusTooManyRequests, "rate_limited", "Ya subiste "+strconv.Itoa(conv.MaxImagesPerHour)+" imágenes en la última hora, que es el tope. Se repone según pasa la hora: prueba en unos 10 minutos.",
			capDetails{Resource: "issue_images", Limit: conv.MaxImagesPerHour, Used: conv.MaxImagesPerHour, Window: waitSeconds(time.Hour), RetryAfter: 600})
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
		failQuota(w, full, full.Error())
	case errors.As(err, &ae):
		a.failAccounts(w, err)
	default:
		slog.Error("api: imágenes de issues", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación con la imagen.")
	}
}

// issueImageGet devuelve los bytes de una imagen o de un adjunto copiado a quien puede leer el texto que lo publicó; sin
// publicar, solo a quien lo subió. Un adjunto sale siempre como descarga, nunca para verlo.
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
	v := conv.Viewer{SinIssues: secciones.Off(p, secciones.Issues)}
	if !c.actor.IsAnonymous() {
		v.UserID = &c.actor.ID
	}
	kind, data, err := a.iss.Conv.IssueImage(r.Context(), p.ID, id, v)
	disposition := "inline"
	if errors.Is(err, conv.ErrNotFound) {
		var name string
		if name, data, err = a.iss.Conv.IssueFile(r.Context(), p.ID, id, v); err == nil {
			kind, disposition = "application/octet-stream", mime.FormatMediaType("attachment", map[string]string{"filename": name})
			if disposition == "" {
				disposition = "attachment"
			}
		}
	}
	if errors.Is(err, conv.ErrNotFound) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa imagen.")
		return
	}
	if err != nil {
		a.failIssueImage(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Disposition", disposition)
	_, _ = w.Write(data)
}
