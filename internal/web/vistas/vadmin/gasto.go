package vadmin

import (
	"context"
	"jighub/internal/estadisticas"
	"jighub/internal/idioma"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
)

var TokenUsagePeriods = []int{7, 30, 90, 365}

func TokenSum(in, out, read, write int64) string { return vbase.TokenCount(in + out + read + write) }

// tokenCountIn separa los millares como el idioma de ctx: con coma en inglés.
func tokenCountIn(ctx context.Context, s string) string {
	if idioma.Actual(ctx) == idioma.ES {
		return s
	}
	return strings.ReplaceAll(s, ".", ",")
}

// yieldShare escribe la parte sin @N con un decimal: 35,0 en español.
func yieldShare(ctx context.Context, f estadisticas.FilaRinde) string {
	return decimalIn(ctx, strconv.FormatFloat(f.ParteSinCambio(), 'f', 1, 64))
}
