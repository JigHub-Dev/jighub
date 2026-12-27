package retencion

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/rls"
)

// DiasAntiguosMiembros es lo que se guarda con qué acceso estaba quien sacaron de una organización, para devolvérselo
// (internal/accounts/reincorporar.go). Es fijo: pasado, ni se ofrece ni se guarda.
const DiasAntiguosMiembros = 90

// PurgarAntiguosMiembros borra lo guardado hace ese tiempo o más en toda la instalación y dice cuántas filas fueron.
func PurgarAntiguosMiembros(ctx context.Context, pool *pgxpool.Pool, now time.Time) (int64, error) {
	ctx = rls.Maintenance(ctx, "retención: borrar los antiguos miembros vencidos de toda la instalación") // idioma: no: motivo interno de RLS
	tag, err := pool.Exec(ctx, `DELETE FROM org_former_members WHERE removed_at <= $1`, now.Add(-DiasAntiguosMiembros*24*time.Hour))
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
