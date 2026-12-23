package vbase

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// textHash es la huella de un texto sin lo que el navegador cambia al enviarlo (saltos de línea y blancos de los extremos).
func TextHash(s string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(ToLF(s))))
	return hex.EncodeToString(sum[:12])
}

// fieldChange dice qué hacer con un campo de un formulario de edición. seen es la huella de lo que el formulario enseñó (campo
// oculto «…_antes»; sin él, manda quien guarda). write: hay que escribirlo, porque la persona lo cambió. clash: además, lo
// guardado (cur) cambió entretanto y dice otra cosa.
func FieldChange(typed, seen, cur string) (write, clash bool) {
	if seen == "" {
		return true, false
	}
	if seen == TextHash(typed) {
		return false, false
	}
	return true, seen != TextHash(cur) && TextHash(typed) != TextHash(cur)
}
