package revert

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/textos"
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
				return "", says(http.StatusConflict, "conflict", func(ctx context.Context) string { return textos.RevisionTroncoRevertirTroncoCerrado.T(ctx, name) })
			}
			return name, nil
		}
	}
	return "", says(http.StatusNotFound, "not_found", func(ctx context.Context) string {
		return textos.RevisionTroncoRevertirSinTroncoDeVersion.T(ctx, strconv.Quote(name))
	})
}
