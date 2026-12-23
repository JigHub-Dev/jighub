package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/avisoentrada"
	"jighub/internal/store"
)

const usoAvisoEntrada = "uso: jighub admin aviso-entrada [poner <texto>|- | quitar]"

// adminAvisoEntrada enseña, pone o quita el aviso de la pantalla de entrada. «poner -» lee el texto de la entrada estándar,
// para varias líneas.
func adminAvisoEntrada(ctx context.Context, pool *pgxpool.Pool, args []string, in io.Reader, out io.Writer) error {
	q := store.New(pool)
	write := func(text string) error {
		_, err := avisoentrada.Write(ctx, q, text, nil, audit.Event{ActorKind: "system"})
		return err
	}
	switch {
	case len(args) == 0:
	case len(args) == 2 && args[0] == "poner":
		text := args[1]
		if text == "-" {
			b, err := io.ReadAll(io.LimitReader(in, 4*avisoentrada.MaxRunes+1024))
			if err != nil {
				return err
			}
			text = string(b)
		}
		clean, err := avisoentrada.Clean(text)
		if err != nil {
			return err
		}
		if clean == "" {
			return errors.New("el texto está vacío; para quitar el aviso usa «quitar»")
		}
		if err := write(clean); err != nil {
			return err
		}
	case len(args) == 1 && args[0] == "quitar":
		if err := write(""); err != nil {
			return err
		}
	default:
		return errors.New(usoAvisoEntrada)
	}
	text, err := avisoentrada.Read(ctx, q)
	if err != nil {
		return err
	}
	if text == "" {
		_, err = fmt.Fprintln(out, "No hay aviso en la pantalla de entrada.")
		return err
	}
	_, err = fmt.Fprintln(out, text)
	return err
}
