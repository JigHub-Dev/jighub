package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// timbreDeLaCola avisa de cada trabajo que queda disponible (internal/timbre). River avisa él mismo al encolar, pero se salta el
// segundo de dos seguidos en la misma cola, y no avisa de un reintento, de un aplazado ni de lo que se escribe a mano: eso lo
// recogía preguntando cada segundo por cada cola. Lo que ya se puede trabajar va a River por su canal; lo de hora futura, al timbre.
// PostgreSQL junta los avisos iguales de una transacción.
const timbreDeLaCola = `
CREATE OR REPLACE FUNCTION jighub_tocar_cola() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    falta bigint := ceil(extract(epoch FROM NEW.scheduled_at - clock_timestamp()) * 1000);
BEGIN
    IF falta <= 0 THEN
        PERFORM pg_notify(TG_TABLE_SCHEMA || '.river_insert', format('{"queue": "%s"}', NEW.queue));
    ELSE
        PERFORM pg_notify(TG_TABLE_SCHEMA || '.jighub', format('cola %s %s', NEW.queue, falta));
    END IF;
    RETURN NULL;
END $$;
CREATE OR REPLACE TRIGGER jighub_timbre_nuevo AFTER INSERT ON river_job
    FOR EACH ROW WHEN (NEW.state = 'available') EXECUTE FUNCTION jighub_tocar_cola();
CREATE OR REPLACE TRIGGER jighub_timbre_vuelve AFTER UPDATE OF state, queue, scheduled_at ON river_job
    FOR EACH ROW WHEN (NEW.state = 'available' AND (OLD.state, OLD.queue, OLD.scheduled_at) IS DISTINCT FROM (NEW.state, NEW.queue, NEW.scheduled_at))
    EXECUTE FUNCTION jighub_tocar_cola();
COMMENT ON FUNCTION jighub_tocar_cola() IS '` + timbreVersion + `'`

// timbreVersion cambia con timbreDeLaCola: solo entonces se vuelve a poner.
const timbreVersion = "timbre 1"

// ponerTimbre deja puestos los disparadores de la cola. La tabla la crean las migraciones de River, que van después de las de
// jighub: por eso no es una de ellas.
func ponerTimbre(ctx context.Context, pool *pgxpool.Pool) error {
	var puesto bool
	if err := pool.QueryRow(ctx, `SELECT coalesce(obj_description(to_regproc('jighub_tocar_cola'), 'pg_proc') = $1, false)
  AND (SELECT count(*) FROM pg_trigger WHERE tgrelid = 'river_job'::regclass AND tgname IN ('jighub_timbre_nuevo', 'jighub_timbre_vuelve')) = 2`, timbreVersion).Scan(&puesto); err != nil {
		return fmt.Errorf("avisos de la cola: %w", err) // idioma: no
	}
	if puesto {
		return nil
	}
	// Poner un disparador frena las escrituras de river_job mientras espera: mismo plazo y reintentos que una migración.
	return sinEstorbar(ctx, "avisos de la cola", func() error { // idioma: no
		return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, ponerPlazo("SET LOCAL")); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, timbreDeLaCola)
			return err
		})
	})
}
