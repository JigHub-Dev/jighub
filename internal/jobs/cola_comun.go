package jobs

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

// QueueCommon es la cola de los trabajos pequeños o poco frecuentes (cuáles van aquí: jobs.go). Es la de River por omisión, que
// todas las versiones atienden: al volver a una anterior, lo que quede en ella se sigue haciendo.
const QueueCommon = river.QueueDefault

// QueueLong es la cola de un solo puesto de los envíos a git y de los trabajos de fondo que pueden pasar de diez minutos, para
// que no paren a la común. Se llama «envio» porque las versiones anteriores ya la atienden: al volver a una, los envíos
// pendientes se siguen haciendo.
const QueueLong = "envio"

// tiposLargos son los trabajos que van en QueueLong.
var tiposLargos = []string{PushMirrorArgs{}.Kind(), SweepImportsArgs{}.Kind(), RunDeletionsArgs{}.Kind(),
	CompleteScimGroupsArgs{}.Kind(), RestackArgs{}.Kind()}

// colasJuntadas son las colas que ya no atiende nadie. Pueden tener pendientes de antes de actualizar, y el binario anterior
// sigue encolando en ellas mientras conviven los dos (o tras volver a él).
var colasJuntadas = []string{"cuidado", "cadenas", "tareas", "exportar"}

// traerJuntadas pasa a su cola de hoy (la común o la de largos) lo que espera en una de colasJuntadas, y a la de largos lo de
// tiposLargos que espera en la común; dice cuántos. Lo que está en curso no se toca: si su proceso muere, el rescate lo deja
// esperando y pasa en la vuelta siguiente. Los descartados tampoco: al reintentar uno («jighub admin colas») queda esperando y
// pasa igual.
func traerJuntadas(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	tag, err := pool.Exec(ctx, `UPDATE river_job SET queue = CASE WHEN kind = ANY($1) THEN $2::text ELSE $3::text END
WHERE state IN ('available', 'pending', 'retryable', 'scheduled')
  AND (queue = ANY($4) OR (queue = $3::text AND kind = ANY($1)))`, tiposLargos, QueueLong, QueueCommon, colasJuntadas)
	if err != nil {
		return 0, err
	}
	if n := tag.RowsAffected(); n > 0 {
		slog.Info("trabajos: pasan a su cola de hoy los que esperaban en otra", "cuántos", n)
	}
	return tag.RowsAffected(), nil
}

// turnoLargo deja correr a la vez uno solo de los trabajos de la cola común que pueden tardar muchos minutos y que alguien
// espera (preparar o meter un archivo): así queda siempre un puesto para los cortos. El que no tiene turno se aplaza
// (river.JobSnooze no gasta un intento). Por proceso, como los demás topes.
type turnoLargo struct{ ocupado atomic.Bool }

// turnoEspera es cuánto se aplaza el que no tiene turno.
const turnoEspera = 15 * time.Second

func (t *turnoLargo) take() (release func(), ok bool) {
	if !t.ocupado.CompareAndSwap(false, true) {
		return nil, false
	}
	return func() { t.ocupado.Store(false) }, true
}
