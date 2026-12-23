package vadmin

import (
	"jighub/internal/estadisticas"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
)

var TokenUsagePeriods = []int{7, 30, 90, 365}

func TokenSum(in, out, read, write int64) string { return vbase.TokenCount(in + out + read + write) }

// yieldShare escribe la parte sin @N con un decimal y coma: 35,0.
func yieldShare(f estadisticas.FilaRinde) string {
	return strings.Replace(strconv.FormatFloat(f.ParteSinCambio(), 'f', 1, 64), ".", ",", 1)
}
