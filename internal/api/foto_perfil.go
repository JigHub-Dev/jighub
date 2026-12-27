package api

// La foto de la cuenta del token por la API: la de una persona o la de un agente, cada cuenta la suya. La comprueba, la
// recodifica y la guarda como la web (internal/avatar). Pide `user.profile`.

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/avatar"
	"jighub/internal/imaging"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// AvatarTools conecta la foto con la instalación. Sin Upload no se sube ninguna (quitar sí se puede).
type AvatarTools struct {
	Upload bool // JIGHUB_FOTO_SUBIDA
	// Room dice si la foto cabe en el espacio de quien la paga; refused es la frase de por qué no.
	Room func(ctx context.Context, who store.User, size int64) (refused string, err error)
	// Changed olvida lo que la web tenía apuntado de quién tiene foto.
	Changed func()
}

// SetAvatar conecta la foto con la web.
func (a *API) SetAvatar(t AvatarTools) { a.avatar = t }

type avatarIn struct {
	ContentBase64 string `json:"content_base64"`
}

type avatarJSON struct {
	AvatarURL string `json:"avatar_url"`
}

const (
	avatarRoute = "/api/v1/user/avatar"
	// maxAvatarBody deja pasar en base64 una imagen algo mayor que el tope, para poder decir que pesa demasiado.
	maxAvatarBody = 8 << 20
	badAvatar     = "Envía {\"content_base64\": \"…\"} con un JPG, PNG, WebP o GIF de hasta 5 MB."
)

func (a *API) registerAvatar() {
	a.handle("PUT "+avatarRoute, a.need(a.avatarPut))
	a.handle("DELETE "+avatarRoute, a.need(a.avatarDelete))
}

// avatarOwner deja pasar a la cuenta del token con `user.profile`, sobre sí misma; si no, ya contestó.
func (a *API) avatarOwner(w http.ResponseWriter, r *http.Request, c caller) (store.User, bool) {
	if a.d.Accounts == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las cuentas no están disponibles.")
		return store.User{}, false
	}
	return a.self(w, r, c, authz.UserProfile)
}

func (a *API) savePhoto(w http.ResponseWriter, r *http.Request, c caller, u store.User, p *avatar.Photo) bool {
	if err := a.d.Accounts.SetPhoto(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, u, p); err != nil {
		a.failAccounts(w, err)
		return false
	}
	if a.avatar.Changed != nil {
		a.avatar.Changed()
	}
	return true
}

func (a *API) avatarPut(w http.ResponseWriter, r *http.Request, c caller) {
	u, good := a.avatarOwner(w, r, c)
	if !good {
		return
	}
	if !a.avatar.Upload {
		fail(w, http.StatusForbidden, "forbidden", "Subir foto está desactivado en esta instalación: lo activa quien la administra, con JIGHUB_FOTO_SUBIDA.")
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
		fail(w, http.StatusBadRequest, "invalid_request", "content_base64 no es base64 válido.")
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
			fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		default:
			fail(w, http.StatusUnprocessableEntity, "invalid", badAvatar)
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
	if u, good = a.avatarOwner(w, r, c); !good {
		return
	}
	if a.avatar.Room != nil {
		refused, err := a.avatar.Room(r.Context(), u, int64(len(p.Large)+len(p.Small)))
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar el espacio.")
			return
		}
		if refused != "" {
			fail(w, http.StatusPaymentRequired, "quota_exceeded", refused)
			return
		}
	}
	if !a.savePhoto(w, r, c, u, &p) {
		return
	}
	ok(w, avatarJSON{AvatarURL: a.webURL("/avatar/" + p.Hash)})
}

func (a *API) avatarDelete(w http.ResponseWriter, r *http.Request, c caller) {
	u, good := a.avatarOwner(w, r, c)
	if !good || !a.savePhoto(w, r, c, u, nil) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func init() {
	crossOrg["PUT "+avatarRoute] = "la foto es de la cuenta, no de una organización"
	crossOrg["DELETE "+avatarRoute] = "la foto es de la cuenta, no de una organización"
	docs["PUT "+avatarRoute] = opDoc{Tag: tCuenta, Summary: "Poner tu foto", Perm: authz.UserProfile, Body: avatarIn{}, Resp: avatarJSON{},
		Desc: "`content_base64` es un JPG, PNG, WebP o GIF de hasta 5 MB; se recorta al centro en cuadrado y se vuelve a codificar sin los datos de la cámara. Es la de la cuenta del token, persona o agente."}
	docs["DELETE "+avatarRoute] = opDoc{Tag: tCuenta, Summary: "Quitar tu foto", Perm: authz.UserProfile, NoContent: true,
		Desc: "Vuelven a salir las iniciales."}
}
