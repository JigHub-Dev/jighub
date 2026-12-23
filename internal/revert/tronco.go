package revert

import (
	"context"
	"net/http"
	"strings"

	"jighub/internal/jigd"
)

// VersionTrunk comprueba el tronco donde se pide revertir y lo devuelve como lo quiere Service.Trunk: "" es principal. Fuera de
// principal solo vale un tronco de versión abierto: el de una propuesta no pasa ni por los frenos por tronco ni por las
// congelaciones (se le limita al unirla), así que revertir allí se hace desde la propuesta.
func VersionTrunk(ctx context.Context, jd *jigd.Client, project, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == jigd.Principal {
		return "", nil
	}
	if !strings.HasPrefix(name, "propuesta/") {
		list, err := jd.Trunks(ctx, project)
		if err != nil {
			return "", err
		}
		for _, t := range list.Trunks {
			if t.Name != name {
				continue
			}
			if t.IsClosed() {
				return "", failf(http.StatusConflict, "conflict", "El tronco %s está cerrado y no admite cambios, ni se reabre. El arreglo va a principal y, si hace falta, se lleva desde allí a un tronco de versión abierto.", name)
			}
			return name, nil
		}
	}
	return "", failf(http.StatusNotFound, "not_found", "No hay un tronco de versión abierto llamado %q donde revertir.", name)
}
