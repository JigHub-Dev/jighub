package vadmin

import (
	"jighub/internal/web/vistas/vbase"
	"time"
)

const QuarantinePath = vbase.RestoredPath + "/cuarentena"

// QuarantineRow es una línea de la lista que tiene algo apartado.
type QuarantineRow struct {
	Line, Where, What string
	At                time.Time
	Account           bool // no se vuelve a eliminar desde aquí
}
