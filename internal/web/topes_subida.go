package web

import (
	"fmt"
	"strings"

	"jighub/internal/jigd"
)

// uploadCaps es la frase con los topes de «jig git upload», la misma en los primeros pasos y en la ayuda. jigd no los anuncia:
// el de la subida es landMB (JIGHUB_LAND_MAX_MB, que pone el mismo despliegue que escribe jigd.toml) y sin él no se promete
// ninguno. El de cada archivo y el de confirmaciones son los de fábrica de jig: ningún despliegue de jighub los escribe, y una
// subida entra en un proyecto sin jig.toml que pueda cambiar el primero.
func uploadCaps(landMB, maxFiles int64) string {
	var caps []string
	if landMB > 0 {
		caps = append(caps, fmt.Sprintf("%d MB por subida", landMB))
	}
	if maxFiles > 0 {
		n := fmt.Sprint(maxFiles)
		if maxFiles >= 1000 {
			n = fmt.Sprintf("%d %03d", maxFiles/1000, maxFiles%1000)
		}
		caps = append(caps, n+" archivos por proyecto")
	}
	caps = append(caps, fmt.Sprintf("%d MB por archivo", jigd.UploadFileBytes>>20), "10 000 confirmaciones")
	last := len(caps) - 1
	return "Admite hasta " + strings.Join(caps[:last], ", ") + " y " + caps[last] + "."
}
