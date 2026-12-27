package webhooks

// Las cabeceras del último intento de una entrega, para depurar un receptor. Las enviadas son las de jighub (la firma va: no es
// el secreto). Las de la respuesta son de un tercero: se tapan las que puedan llevar credenciales, la dirección, el token y el
// secreto, y se acotan.

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Headers son las cabeceras enviadas y las de la respuesta; Response falta si no hubo respuesta.
type Headers struct {
	Request  map[string]string `json:"request,omitempty"`
	Response map[string]string `json:"response,omitempty"`
}

const (
	maxHeaders     = 30
	maxHeaderBytes = 512
)

// secretHeaderWords: una cabecera cuyo nombre lleve alguna no enseña su valor.
var secretHeaderWords = []string{"auth", "cookie", "credential", "key", "passwd", "password", "secret", "session", "token"}

func sentHeaders(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for name := range h {
		out[name] = h.Get(name)
	}
	return out
}

// sentWith añade el tamaño del cuerpo, que la biblioteca pone al escribir: quien no consigue cuadrar la firma compara con
// lo que leyó.
func sentWith(h http.Header, size int) map[string]string {
	out := sentHeaders(h)
	out["Content-Length"] = strconv.Itoa(size)
	return out
}

func replyHeaders(h http.Header, address, token string, secrets ...string) map[string]string {
	out := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(h)) {
		if len(out) >= maxHeaders {
			break
		}
		if len(name) > 100 {
			continue
		}
		out[name] = replyValue(name, strings.Join(h[name], ", "), address, token, secrets)
	}
	return out
}

func replyValue(name, v, address, token string, secrets []string) string {
	lower := strings.ToLower(name)
	if slices.ContainsFunc(secretHeaderWords, func(w string) bool { return strings.Contains(lower, w) }) {
		return hidden
	}
	if scheme, _, ok := strings.Cut(strings.ToLower(v), " "); ok && (scheme == "bearer" || scheme == "basic") {
		return hidden
	}
	v = scrub(v, address, token)
	for _, s := range secrets {
		if s != "" {
			v = strings.ReplaceAll(v, s, hidden)
		}
	}
	// Una dirección de otro puede llevar su credencial en la ruta o en la consulta.
	switch {
	case lower == "location" || lower == "content-location":
		v = MaskURL(v)
	case strings.Contains(v, "://") && strings.Contains(v, "?"):
		v = hidden
	}
	if len(v) > maxHeaderBytes {
		v = v[:maxHeaderBytes]
	}
	return strings.ToValidUTF8(v, "")
}

// keepHeaders guarda las del intento; no hacerlo no cambia cómo fue la entrega.
func (s *Service) keepHeaders(ctx context.Context, id uuid.UUID, h Headers) {
	raw, _ := json.Marshal(h)
	if err := s.q.SetDeliveryHeaders(ctx, store.SetDeliveryHeadersParams{ID: id, Headers: raw}); err != nil {
		slog.Warn("webhooks: no se pudieron anotar las cabeceras", "entrega", id, "error", err)
	}
}
