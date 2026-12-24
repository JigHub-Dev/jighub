package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/store"
)

const usoCerrarSesiones = "uso: jighub admin cerrar-sesiones <usuario>|--todas [--con-tokens]"

// adminCerrarSesiones corta los accesos abiertos de una cuenta, o de todas, cuando se sospecha que alguien entró.
func adminCerrarSesiones(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, args []string, out io.Writer) error {
	handle, todas, tokens, err := leerCerrarSesiones(args)
	if err != nil {
		return err
	}
	user := uuid.Nil
	if !todas {
		u, err := store.New(pool).GetUserByHandle(ctx, handle)
		if err != nil {
			return fmt.Errorf("no existe la cuenta @%s", handle)
		}
		user = u.ID
	}
	a, err := auth.New(pool, store.New(pool), cfg.BaseURL, cfg.Secure())
	if err != nil {
		return err
	}
	c, err := a.CloseAccess(ctx, user, tokens)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Sesiones cerradas: %d\n", c.Sessions)
	if !tokens {
		fmt.Fprintln(out, "Los tokens de la API y las aplicaciones autorizadas siguen valiendo, y los agentes siguen activos: para revocarlos, --con-tokens.")
		return nil
	}
	fmt.Fprintf(out, "Tokens de la API revocados: %d\nAutorizaciones de aplicaciones y terminales revocadas: %d\n", c.Tokens, c.Apps)
	fmt.Fprintln(out, "Los ejecutores pierden su autorización (hay que volver a entrar en ellos). No se tocan las claves de despliegue, los tokens SCIM ni los secretos de webhooks: se cambian en sus pantallas.")
	return nil
}

// leerCerrarSesiones exige decir a quién: una cuenta o --todas, nunca las dos ni ninguna.
func leerCerrarSesiones(args []string) (handle string, todas, tokens bool, err error) {
	for _, a := range args {
		switch {
		case a == "--todas":
			todas = true
		case a == "--con-tokens":
			tokens = true
		case strings.HasPrefix(a, "-") || handle != "":
			return "", false, false, errors.New(usoCerrarSesiones)
		default:
			handle = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(a)), "@")
		}
	}
	if todas == (handle != "") {
		return "", false, false, errors.New(usoCerrarSesiones)
	}
	return handle, todas, tokens, nil
}
