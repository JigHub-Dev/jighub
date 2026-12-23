package api

// El cursor de las listas ordenadas por fecha y, a igual fecha, por id, cuyo tamaño de página es fijo: solo leen `cursor`.

import (
	"net/http"
	"time"

	"github.com/google/uuid"
)

// dateCursor apunta al último elemento entregado.
func dateCursor(at time.Time, id uuid.UUID) string {
	return encodeCursor(at.UTC().Format(time.RFC3339Nano) + "|" + id.String())
}

// dateCursorOf lee `cursor`; sin él devuelve la hora cero. Si no vale, responde 400 y ok es false.
func dateCursorOf(w http.ResponseWriter, r *http.Request) (at time.Time, id uuid.UUID, ok bool) {
	c := r.URL.Query().Get("cursor")
	if c == "" {
		return time.Time{}, uuid.Nil, true
	}
	key, err := decodeCursor(c)
	if err == nil {
		at, id, err = parseDeliveryCursor(key)
	}
	if err != nil || at.IsZero() {
		fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
		return time.Time{}, uuid.Nil, false
	}
	return at, id, true
}
