// Package llaves guarda las claves derivadas de la maestra que tienen algo de fuera atado a ellas: la VAPID de los avisos del
// teléfono (cada suscripción del navegador), la de las huellas de claves filtradas (lo ya marcado) y la de los enlaces de baja
// (los correos ya enviados). La primera vez se derivan como siempre y quedan guardadas cifradas, así que cambiar
// JIGHUB_SECRET_KEY solo las vuelve a cifrar y nada de lo de fuera deja de valer (docs/ROTAR-CLAVES.md).
package llaves

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/secretbox"
)

// Los nombres de lo que se guarda.
const (
	Avisos  = "avisos-telefono"
	Huellas = "huellas-claves"
	Baja    = "baja-correo"
)

// Nombres son todas, en el orden en que se listan.
var Nombres = []string{Avisos, Huellas, Baja}

// DB es lo que hace falta de la base (lo cumplen *pgxpool.Pool y pgx.Tx).
type DB interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func aad(name string) string { return "instalacion:" + name }

// Cargar devuelve la clave guardada con ese nombre; si no la hay, la deriva y la guarda. derive recibe la clave maestra: con
// una rotación en marcha, la anterior, que es de la que venía saliendo. Si lo guardado no se puede abrir (se perdió la clave
// con la que se cifró) sirve la derivada de la actual, sin pisar lo guardado, y queda avisado en el registro.
func Cargar(ctx context.Context, db DB, master []byte, name string, derive func([]byte) ([]byte, error)) ([]byte, error) {
	sealed, err := leer(ctx, db, name)
	if errors.Is(err, pgx.ErrNoRows) {
		keys := secretbox.Claves(master)
		value, err := derive(keys[len(keys)-1])
		if err != nil {
			return nil, err
		}
		box, err := secretbox.Seal(master, aad(name), value)
		if err != nil {
			return nil, err
		}
		// Dos procesos a la vez: gana el primero y los dos leen lo mismo.
		if _, err := db.Exec(ctx, `INSERT INTO installation_keys (name, sealed) VALUES ($1, $2) ON CONFLICT (name) DO NOTHING`, name, box); err != nil {
			return nil, fmt.Errorf("llaves: no se pudo guardar %s: %w", name, err) // idioma: no: registro o mensaje para quien opera
		}
		sealed, err = leer(ctx, db, name)
		if err != nil {
			return nil, fmt.Errorf("llaves: no se pudo leer %s: %w", name, err) // idioma: no: registro o mensaje para quien opera
		}
	} else if err != nil {
		return nil, fmt.Errorf("llaves: no se pudo leer %s: %w", name, err) // idioma: no: registro o mensaje para quien opera
	}
	value, err := secretbox.Open(master, aad(name), sealed)
	if err != nil {
		slog.Warn("llaves: la clave de cifrado no abre lo guardado; se usa la derivada de la actual (jighub admin claves)", "nombre", name)
		return derive(master)
	}
	return value, nil
}

func leer(ctx context.Context, db DB, name string) ([]byte, error) {
	var sealed []byte
	err := db.QueryRow(ctx, `SELECT sealed FROM installation_keys WHERE name = $1`, name).Scan(&sealed)
	return sealed, err
}

// Fila es una clave guardada, sin su valor.
type Fila struct {
	Nombre string
	Creada time.Time
}

// Listar dice cuáles hay guardadas y desde cuándo.
func Listar(ctx context.Context, db DB) ([]Fila, error) {
	rows, err := db.Query(ctx, `SELECT name, created_at FROM installation_keys ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Fila])
}

// Renovar cambia una guardada por otra al azar: es para cuando se filtró. Lo de fuera atado a la anterior deja de valer.
// Los procesos en marcha siguen con la de antes hasta reiniciar.
func Renovar(ctx context.Context, db DB, master []byte, name string, derive func([]byte) ([]byte, error)) error {
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		return err
	}
	value, err := derive(seed)
	if err != nil {
		return err
	}
	box, err := secretbox.Seal(master, aad(name), value)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `INSERT INTO installation_keys (name, sealed) VALUES ($1, $2)
		ON CONFLICT (name) DO UPDATE SET sealed = EXCLUDED.sealed, created_at = now()`, name, box)
	return err
}
