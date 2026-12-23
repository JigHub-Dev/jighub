package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"jighub/internal/conv"
)

// textVersion es la marca del título y el texto que vio quien leyó (`text_version`). Quien edita la devuelve en el PATCH: si
// alguno de los dos ya es otro, no se escribe nada encima.
func textVersion(title, body string) string {
	h := sha256.Sum256([]byte(title + "\x00" + body))
	return hex.EncodeToString(h[:8])
}

const textChangedMessage = "El título o el texto cambió desde que lo leíste. Vuelve a leerlo y repite el cambio sobre lo de ahora, con el `text_version` que traiga."

// failTextChanged contesta a un PATCH escrito sobre un título o un texto que ya no son esos.
func failTextChanged(w http.ResponseWriter) {
	fail(w, http.StatusConflict, "text_changed", textChangedMessage)
}

// sameText dice si seen es la marca de title y del texto que tiene sub ahora, y devuelve ese texto.
func sameText(w http.ResponseWriter, r *http.Request, s *conv.Service, sub conv.Subject, title, seen string) (string, bool) {
	d, err := s.Description(r.Context(), sub)
	if err != nil {
		failPage(w, err)
		return "", false
	}
	if textVersion(title, d.Raw) != seen {
		failTextChanged(w)
		return "", false
	}
	return d.Raw, true
}
