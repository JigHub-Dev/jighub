package enclaro

import (
	"context"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Volvio cuenta de un cambio retenido que ya se revirtió y del que otro posterior volvió a traer parte (jig da
// reverted_by, back_by y back_paths). Vacío si sigue sin revertir. limpiar deja cada ruta, que es texto ajeno, como la
// enseña quien la pinta; nil: sin rutas.
func Volvio(revirtio, trajo uint64, rutas []string, limpiar func(string) string) string {
	return VolvioIn(idioma.Con(context.Background(), string(idioma.ES)), revirtio, trajo, rutas, limpiar)
}

// VolvioIn es Volvio en el idioma de ctx, para la web.
func VolvioIn(ctx context.Context, revirtio, trajo uint64, rutas []string, limpiar func(string) string) string {
	if revirtio == 0 {
		return ""
	}
	s := textos.ProyectoBaseAVolvio.T(ctx, revirtio, trajo)
	if limpiar == nil || len(rutas) == 0 {
		return s
	}
	ver := make([]string, len(rutas))
	for i, r := range rutas {
		ver[i] = limpiar(r)
	}
	return s + " (" + strings.Join(ver, ", ") + ")"
}
