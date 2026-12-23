package api

// La imagen de un proyecto (docs/diseno/imagen-del-proyecto.md) por la API. La recibe, la recodifica y la guarda como la web;
// lo que cambia es quién puede: un token con `project.image`, que se marca al crearlo o al aprobar `jh`. La persona tiene que
// poder hoy, y un agente además trabajar en el proyecto (authz.ProjectImage).

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/gallery"
	"jighub/internal/imaging"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// ProjectImageTools conecta la imagen con el tope de espacio de la web. Sin Room no hay cupo.
type ProjectImageTools struct {
	// Room aparta el sitio de la imagen antes de prepararla; refused es la frase de por qué no cabe.
	Room func(ctx context.Context, org, user uuid.UUID) (release func(), refused string, err error)
}

// SetProjectImage pone el tope de espacio.
func (a *API) SetProjectImage(t ProjectImageTools) { a.projectImage = t }

type projectImageIn struct {
	ContentBase64 string `json:"content_base64"`
}

type projectImageJSON struct {
	// Version cambia con el contenido.
	Version string `json:"version"`
}

const (
	projectImageRoute = "/api/v1/projects/{org}/{project}/image"
	// maxProjectImageBody deja pasar en base64 una imagen algo mayor que el tope, para poder decir que pesa demasiado.
	maxProjectImageBody = 6 << 20
	badProjectImage     = "Envía {\"content_base64\": \"…\"} con un JPG, PNG o WebP de hasta 4 MB."
)

func init() {
	const who = " Pide `project.image`, que la persona marca al crear el token o al aprobar `jh`; un agente además tiene que " +
		"trabajar en el proyecto y que quien responde por él pueda hoy."
	docs["PUT "+projectImageRoute] = opDoc{Tag: tProys, Summary: "Poner la imagen de un proyecto", Perm: authz.ProjectImage, Body: projectImageIn{}, Resp: projectImageJSON{},
		Desc: "`content_base64` es un JPG, PNG o WebP de hasta 4 MB; se recorta y recodifica como en la web y sustituye a la anterior." + who}
	docs["DELETE "+projectImageRoute] = opDoc{Tag: tProys, Summary: "Quitar la imagen de un proyecto", Perm: authz.ProjectImage, NoContent: true,
		Desc: "Vuelve a verse la imagen del README o la portada generada." + who}
}

func (a *API) registerProjectImage() {
	a.handle("PUT "+projectImageRoute, a.need(a.projectImagePut))
	a.handle("DELETE "+projectImageRoute, a.need(a.projectImageDelete))
}

func (a *API) mayImage(w http.ResponseWriter, r *http.Request, c caller, p store.Project) bool {
	if c.token != nil && a.can(r.Context(), c, authz.ProjectImage, p) {
		return true
	}
	a.deny(w, r, c, authz.ProjectImage, "project", p.ID.String())
	return false
}

func (a *API) auditImage(r *http.Request, c caller, org, project uuid.UUID, action string) {
	a.au.Log(r.Context(), audit.Event{OrgID: &org, Action: action, ResourceKind: "project", ResourceID: project.String(), IP: c.ip,
		Detail: map[string]any{"origen": "api"}}.By(c.actor))
}

func (a *API) projectImagePut(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.mayImage(w, r, c, p) {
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
	got, err := tope.Receive(r.Context(), w, r.ContentLength, http.MaxBytesReader(w, r.Body, maxProjectImageBody))
	if err != nil {
		w.Header().Set("Connection", "close")
		var tooLarge *http.MaxBytesError
		var busy *tope.MemoryError
		switch {
		case errors.As(err, &busy):
			failMemory(w, err)
		case errors.As(err, &tooLarge):
			failTooBig(w, badProjectImage, "image_body", tooLarge.Limit)
		default:
			fail(w, http.StatusRequestTimeout, "too_slow", "El cuerpo llegaba demasiado despacio. Vuelve a enviarlo.")
		}
		return
	}
	defer got.Close()
	free, ok2 := wikiUploads.Acquire(r.Context()) // los mismos turnos que las demás imágenes
	if !ok2 {
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", imaging.ErrBusy.Error())
		return
	}
	defer free()
	var in projectImageIn
	if !decodeFrom(w, r, got, &in, bodyRules{strict: true}) {
		return
	}
	data, err := base64.StdEncoding.DecodeString(in.ContentBase64)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", "content_base64 no es base64 válido.")
		return
	}
	if a.projectImage.Room != nil {
		release, refused, err := a.projectImage.Room(r.Context(), org.ID, c.actor.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar el espacio.")
			return
		}
		if refused != "" {
			fail(w, http.StatusPaymentRequired, "quota_exceeded", refused)
			return
		}
		defer release()
	}
	cover, err := gallery.PrepareCover(r.Context(), data)
	if err != nil {
		var bad imaging.Error
		var mem *tope.MemoryError
		switch {
		case errors.Is(err, imaging.ErrBusy):
			w.Header().Set("Retry-After", "5")
			fail(w, http.StatusServiceUnavailable, "server_busy", imaging.ErrBusy.Error())
		case errors.As(err, &bad):
			fail(w, http.StatusUnprocessableEntity, "invalid", bad.Error())
		case errors.As(err, &mem):
			failMemory(w, err)
		default:
			fail(w, http.StatusUnprocessableEntity, "invalid", badProjectImage)
		}
		return
	}
	// Recibir y preparar pudo tardar: el token y el permiso se vuelven a mirar antes de publicar.
	c, err = a.reauth(r, c)
	if errors.Is(err, tokens.ErrInvalidToken) {
		a.failStale(w, err)
		return
	} else if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo validar el token.")
		return
	}
	_, now, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if now.ID != p.ID || now.ArchivedAt.Valid {
		fail(w, http.StatusConflict, "conflict", "El proyecto cambió o se archivó mientras subías. Léelo otra vez y, si sigue activo, vuelve a subirla.")
		return
	}
	if !a.mayImage(w, r, c, now) {
		return
	}
	by := c.actor.ID
	if err := a.d.Q.UpsertProjectCover(r.Context(), store.UpsertProjectCoverParams{ProjectID: p.ID, Mime: gallery.CoverMIME, Data: cover.Data, Version: cover.Version, UploadedBy: &by}); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar la imagen.")
		return
	}
	a.auditImage(r, c, org.ID, p.ID, "project.cover.set")
	ok(w, projectImageJSON{Version: cover.Version})
}

func (a *API) projectImageDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.mayImage(w, r, c, p) {
		return
	}
	n, err := a.d.Q.DeleteProjectCover(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo quitar la imagen.")
		return
	}
	if n > 0 {
		a.auditImage(r, c, org.ID, p.ID, "project.cover.remove")
	}
	w.WriteHeader(http.StatusNoContent)
}
