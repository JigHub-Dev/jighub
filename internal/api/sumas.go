package api

// Sumas de comprobación de lo que se baja: la línea que entiende «sha256sum -c».

import (
	"encoding/hex"
	"strings"
)

// SumLine es «<huella en hex>  <nombre>» con su salto. El nombre no puede partir la línea ni escapar de ella.
func SumLine(sum []byte, name string) string {
	clean := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return '_'
		}
		return r
	}, name)
	return hex.EncodeToString(sum) + "  " + clean + "\n"
}
