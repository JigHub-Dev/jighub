package main

// «jighub admin cuentas desactivar|reactivar <usuario>»: cortar una cuenta cuando no se puede entrar en la web.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func adminCuentaEstado(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	if len(args) != 2 {
		return errors.New(usoCuentas)
	}
	disabled := args[0] == "desactivar"
	u, err := accounts.New(pool, authz.New(store.New(pool))).SetDisabledFromServer(ctx, strings.TrimPrefix(args[1], "@"), disabled)
	if err != nil {
		return err
	}
	if disabled {
		fmt.Fprintf(out, "Cuenta @%s desactivada: se cerraron sus sesiones y se revocaron sus tokens.\n", u.Handle)
		return nil
	}
	fmt.Fprintf(out, "Cuenta @%s reactivada. Sus tokens revocados siguen revocados: tendrá que crear otros.\n", u.Handle)
	return nil
}
