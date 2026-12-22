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

const usoRotarSecreto = "uso: " + claveNueva + "=… jighub admin rotar-secreto   (con jighub parado)\n" +
	"     jighub admin rotar-secreto --probar                 (solo mira que la clave actual abra todo)"

func adminRotarSecreto(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, args []string, nuevaEnv string, out io.Writer) error {
	probar := len(args) == 1 && args[0] == "--probar"
	if len(args) != 0 && !probar {
		return errors.New(usoRotarSecreto)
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
	vieja, err := secretbox.LoadMasterKey(cfg.SecretKey, cfg.DataDir)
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
