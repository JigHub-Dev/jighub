package api

// La imagen de una organización por la API, con org.profile marcado (org_pagina_editar.go). Se recodifica como la foto de
// perfil (internal/avatar).

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/avatar"
	"jighub/internal/campoerr"
	"jighub/internal/imaging"
	"jighub/internal/subidas"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

type orgImageJSON struct {
	ImageURL string `json:"image_url"`
}

var badImage = campoerr.Dato{Field: "content_base64", Expected: "una imagen admitida, en base64"}

const orgImageRoute = "/api/v1/orgs/{org}/image"

func (a *API) registerOrgImage() {
	a.handle("PUT "+orgImageRoute, a.need(a.orgImagePut))
	a.handle("DELETE "+orgImageRoute, a.need(a.orgImageDelete))
}

func init() {
	const who = "Pide `org.profile` marcado (token personal, sesión de `jh` o token de un agente cuyo responsable sea dueño) y sin recortar a proyectos."
	docs["PUT "+orgImageRoute] = opDoc{Tag: tOrgs, Summary: "Poner la imagen de una organización", Perm: authz.OrgProfile, Body: avatarIn{}, Resp: orgImageJSON{},
		Desc: "JPG, PNG, WebP o GIF de hasta 5 MB en `content_base64`; se recorta al centro en cuadrado y se guarda sin metadatos. " + who}
	docs["DELETE "+orgImageRoute] = opDoc{Tag: tOrgs, Summary: "Quitar la imagen de una organización", Perm: authz.OrgProfile, NoContent: true, Desc: who}
}

func (a *API) orgImagePut(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForPage(w, r, c)
	if !good {
		return
	}
	com, good := a.community(w)
	if !good {
		return
	}
	if !a.avatar.Upload {
		fail(w, http.StatusForbidden, "forbidden", "Subir imágenes está desactivado en esta instalación: lo activa quien la administra, con JIGHUB_FOTO_SUBIDA.")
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
	got, err := tope.Receive(r.Context(), w, r.ContentLength, http.MaxBytesReader(w, r.Body, maxAvatarBody))
	if err != nil {
		w.Header().Set("Connection", "close")
		var tooLarge *http.MaxBytesError
		var busy *tope.MemoryError
		switch {
		case errors.As(err, &busy):
			failMemory(w, err)
		case errors.As(err, &tooLarge):
			failTooBig(w, badAvatar, "image_body", tooLarge.Limit)
		default:
			fail(w, http.StatusRequestTimeout, "too_slow", "El cuerpo llegaba demasiado despacio. Vuelve a enviarlo.")
		}
		return
	}
	defer got.Close()
	free, turn := wikiUploads.Acquire(r.Context()) // los mismos turnos que las demás imágenes
	if !turn {
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", imaging.ErrBusy.Error())
		return
	}
	defer free()
	var in avatarIn
	if !decodeFrom(w, r, got, &in, bodyRules{strict: true}) {
		return
	}
	data, err := base64.StdEncoding.DecodeString(in.ContentBase64)
	if err != nil {
		failDetails(w, http.StatusBadRequest, "invalid_request", "content_base64 no es base64 válido.", badImage)
		return
	}
	p, err := avatar.Process(r.Context(), data, avatar.Crop{})
	if err != nil {
		var mem *tope.MemoryError
		switch {
		case errors.Is(err, imaging.ErrBusy):
			w.Header().Set("Retry-After", "5")
			fail(w, http.StatusServiceUnavailable, "server_busy", imaging.ErrBusy.Error())
		case errors.As(err, &mem):
			failMemory(w, err)
		case errors.Is(err, avatar.ErrSize), errors.Is(err, avatar.ErrType), errors.Is(err, avatar.ErrPixels), errors.Is(err, avatar.ErrBroken):
			failDetails(w, http.StatusUnprocessableEntity, "invalid", err.Error(), badImage)
		default:
			failDetails(w, http.StatusUnprocessableEntity, "invalid", badAvatar, badImage)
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
	if org, good = a.orgForPage(w, r, c); !good {
		return
	}
	if err := com.SetOrgImage(r.Context(), org.ID, &p); err != nil {
		a.failCommunity(w, err)
		return
	}
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: audit.OrgPageUpdated, ResourceKind: "org", ResourceID: org.Slug,
		IP: c.ip, Detail: map[string]any{"imagen": true, "origen": "api"}}.By(c.actor))
	ok(w, orgImageJSON{ImageURL: a.webURL("/orgs/" + org.Slug + "/imagen?v=" + p.Hash)})
}

func (a *API) orgImageDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForPage(w, r, c)
	if !good {
		return
	}
	com, good := a.community(w)
	if !good {
		return
	}
	if err := com.SetOrgImage(r.Context(), org.ID, nil); err != nil {
		a.failCommunity(w, err)
		return
	}
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: audit.OrgPageUpdated, ResourceKind: "org", ResourceID: org.Slug,
		IP: c.ip, Detail: map[string]any{"imagen": false, "origen": "api"}}.By(c.actor))
	w.WriteHeader(http.StatusNoContent)
}
