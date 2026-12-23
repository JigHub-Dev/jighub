package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/claves"
	"jighub/internal/config"
	"jighub/internal/llaves"
	"jighub/internal/notify"
	"jighub/internal/push"
	"jighub/internal/rotarsecreto"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// derivadas es cómo sale de la clave maestra cada una de las que se guardan (internal/llaves).
var derivadas = map[string]func([]byte) ([]byte, error){
	llaves.Avisos:  push.Derive,
	llaves.Huellas: func(m []byte) ([]byte, error) { return claves.Key(m), nil },
	llaves.Baja:    func(m []byte) ([]byte, error) { return notify.UnsubscribeKey(m), nil },
}

// seNota es lo que deja de valer al renovar cada una.
var seNota = map[string]string{
	llaves.Avisos:  "cada persona tiene que volver a activar los avisos del teléfono",
	llaves.Huellas: "una clave filtrada ya marcada en un proyecto puede aparecer otra vez como nueva",
	llaves.Baja:    "los enlaces de baja de los correos ya enviados dejan de valer",
}

// adminClaves dice qué claves tiene la instalación, sin imprimir ninguna, y renueva las derivadas.
func adminClaves(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, args []string, out io.Writer) error {
	renew := len(args) == 2 && args[0] == "renovar" && slices.Contains(llaves.Nombres, args[1])
	if len(args) != 0 && !renew {
		return errors.New("uso: jighub admin claves [renovar " + strings.Join(llaves.Nombres, "|") + "]")
	}
	master, err := secretbox.LoadExistingMasterKey(cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return err
	}
	if renew {
		return renovarDerivada(ctx, pool, master, args[1], out)
	}

	fuente := "secret.key, en la carpeta de datos"
	if cfg.SecretKey != "" {
		fuente = "JIGHUB_SECRET_KEY"
	}
	fmt.Fprintln(out, "Clave de cifrado:", fuente)
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, err := rotarsecreto.Comprobar(ctx, tx, master) // ella sola, sin la anterior
	_ = tx.Rollback(ctx)
	rotando := cfg.SecretKeyAnterior != ""
	switch {
	case err != nil && rotando:
		fmt.Fprintln(out, "  cambio a medias: queda algo cifrado con la anterior. Sigue con «jighub admin rotar-secreto».")
	case err != nil:
		fmt.Fprintln(out, "  no abre todo lo guardado:", err)
	case rotando:
		fmt.Fprintf(out, "  abre sola los %d secretos: quita JIGHUB_SECRET_KEY_ANTERIOR y reinicia.\n", in.Secretos)
	default:
		fmt.Fprintf(out, "  abre los %d secretos cifrados.\n", in.Secretos)
	}

	keys, err := store.New(pool).ListSigningKeys(ctx)
	if err != nil {
		return err
	}
	const dia = "2006-01-02 15:04 UTC"
	fmt.Fprintln(out, "Claves de firma publicadas en /.well-known/jwks.json:")
	for i, k := range keys {
		estado := "actual"
		switch at := k.CreatedAt.Time.Add(tokens.KeyActivateAfter); {
		case k.RetireAt.Valid:
			estado = "retirada, publicada hasta " + k.DropAt.Time.UTC().Format(dia)
		case time.Now().Before(at) && i < len(keys)-1: // sin otra anterior (instalación nueva) ya firma
			estado = "nueva, empieza a firmar " + at.UTC().Format(dia)
		}
		fmt.Fprintf(out, "  %s  creada %s; %s\n", k.Kid, k.CreatedAt.Time.UTC().Format(dia), estado)
	}

	filas, err := llaves.Listar(ctx, pool)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "Derivadas guardadas (se conservan al cambiar la clave de cifrado):")
	for _, f := range filas {
		fmt.Fprintf(out, "  %s  desde %s\n", f.Nombre, f.Creada.UTC().Format(dia))
	}
	if len(filas) == 0 {
		fmt.Fprintln(out, "  ninguna todavía (se guardan al arrancar jighub)")
	}
	fmt.Fprintln(out, "Sesiones y tokens: «jighub admin cerrar-sesiones». El resto: docs/ROTAR-CLAVES.md.")
	return nil
}

func renovarDerivada(ctx context.Context, pool *pgxpool.Pool, master []byte, name string, out io.Writer) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := llaves.Renovar(ctx, tx, master, name, derivadas[name]); err != nil {
		return err
	}
	if name == llaves.Avisos { // las suscripciones están atadas a la de antes
		if _, err := tx.Exec(ctx, "DELETE FROM push_devices"); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s renovada: %s. Reinicia jighub para que la use.\n", name, seNota[name])
	return nil
}
