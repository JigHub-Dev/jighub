package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/config"
	"jighub/internal/rotarsecreto"
	"jighub/internal/secretbox"
)

// claveNueva llega por el entorno: como argumento quedaría en el historial y a la vista en la lista de procesos.
const claveNueva = "JIGHUB_SECRET_KEY_NUEVA"

const usoRotarSecreto = "uso: jighub admin rotar-secreto                     (en marcha: con la nueva en JIGHUB_SECRET_KEY y la de antes en JIGHUB_SECRET_KEY_ANTERIOR)\n" +
	"     " + claveNueva + "=… jighub admin rotar-secreto   (con jighub parado)\n" +
	"     jighub admin rotar-secreto --probar                 (solo mira que la clave actual abra todo)"

func adminRotarSecreto(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, args []string, nuevaEnv string, out io.Writer) error {
	probar := len(args) == 1 && args[0] == "--probar"
	if len(args) != 0 && !probar {
		return errors.New(usoRotarSecreto)
	}
	if cfg.SecretKeyAnterior != "" {
		if nuevaEnv != "" {
			return errors.New("o " + claveNueva + " (con jighub parado) o JIGHUB_SECRET_KEY_ANTERIOR (en marcha), no las dos")
		}
		return rotarEnMarcha(ctx, cfg, pool, probar, out)
	}
	var nueva []byte
	if !probar {
		if nuevaEnv == "" {
			return errors.New(usoRotarSecreto)
		}
		// Con la clave en un archivo, un corte entre confirmar la base y escribirlo dejaría la nueva sin guardar en ningún sitio.
		if cfg.SecretKey == "" {
			return errors.New("la clave actual está en secret.key: ponla primero en JIGHUB_SECRET_KEY")
		}
		var err error
		if nueva, err = secretbox.LoadMasterKey(nuevaEnv, ""); err != nil {
			return fmt.Errorf("%s no vale: %w", claveNueva, err)
		}
	}
	vieja, err := secretbox.LoadExistingMasterKey(cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return err
	}
	if bytes.Equal(vieja, nueva) {
		return errors.New(claveNueva + " es la misma que la actual")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if probar {
		in, err := rotarsecreto.Comprobar(ctx, tx, vieja)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "la clave abre los %d secretos cifrados\n", in.Secretos)
		return nil
	}
	// Con jighub en marcha, lo que guardara mientras tanto quedaría con la clave vieja. Las conexiones de esta orden no cuentan.
	mias := []int32{int32(tx.Conn().PgConn().PID())}
	for _, c := range pool.AcquireAllIdle(ctx) {
		mias = append(mias, int32(c.Conn().PgConn().PID()))
		defer c.Release()
	}
	var otras int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND usename = current_user AND pid <> ALL($1)`, mias).Scan(&otras); err != nil {
		return err
	}
	if otras > 0 {
		return fmt.Errorf("hay %d conexiones abiertas a la base: para jighub (y el respaldo, si está en marcha) y repite; no se cambió nada", otras)
	}
	in, err := rotarsecreto.Rotar(ctx, tx, vieja, nueva)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Fprintf(out, "%d secretos cifrados con la clave nueva; %d teléfonos tienen que volver a activar los avisos.\n"+
		"Ahora pon la clave nueva en JIGHUB_SECRET_KEY y arranca jighub. Guarda la vieja: los respaldos anteriores la necesitan.\n",
		in.Secretos, in.Telefonos)
	return nil
}

// rotarEnMarcha vuelve a cifrar con la clave actual lo que siga con la anterior, sin parar jighub: todos sus procesos tienen
// que haber arrancado ya con las dos. Con probar solo mira si queda algo que la clave actual no abra sola.
func rotarEnMarcha(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, probar bool, out io.Writer) error {
	if err := secretbox.DeclararAnterior(cfg.SecretKey, cfg.SecretKeyAnterior); err != nil {
		return err
	}
	actual, err := secretbox.LoadMasterKey(cfg.SecretKey, "")
	if err != nil {
		return err
	}
	anterior := secretbox.Claves(actual)[1]
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if probar {
		in, err := rotarsecreto.Comprobar(ctx, tx, actual)
		if err != nil {
			return fmt.Errorf("la clave actual todavía no abre todo (%w): ejecuta «jighub admin rotar-secreto» y no quites aún la anterior", err)
		}
		fmt.Fprintf(out, "la clave actual abre sola los %d secretos cifrados: ya puedes quitar JIGHUB_SECRET_KEY_ANTERIOR\n", in.Secretos)
		return nil
	}
	in, err := rotarsecreto.RotarEnMarcha(ctx, tx, anterior, actual)
	if err != nil {
		return err
	}
	// Antes de confirmar: la actual sola tiene que abrirlo todo.
	if _, err := rotarsecreto.Comprobar(ctx, tx, actual); err != nil {
		return fmt.Errorf("no se cambió nada: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Fprintf(out, "%d secretos pasados a la clave actual (%d ya lo estaban); %d teléfonos tienen que volver a activar los avisos.\n"+
		"Ahora quita JIGHUB_SECRET_KEY_ANTERIOR y reinicia jighub. Guarda la clave vieja: los respaldos anteriores la necesitan.\n",
		in.Secretos, in.YaNuevos, in.Telefonos)
	return nil
}
