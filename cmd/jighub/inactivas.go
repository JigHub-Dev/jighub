package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/cuentas"
	"jighub/internal/store"
)

const usoInactivas = "uso: jighub admin inactivas [--dias <n>] | inactivas automatico <días>|apagado"

// adminInactivas enseña quién lleva tiempo sin actividad y enciende o apaga la desactivación automática. Desactivar en bloque
// a mano se hace con jh o la API, que dejan a nombre de quién queda.
func adminInactivas(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	q := store.New(pool)
	if len(args) == 2 && args[0] == "automatico" {
		days := 0
		if args[1] != "apagado" {
			n, err := strconv.Atoi(args[1])
			if err != nil || accounts.CheckInactiveDays(n) != nil {
				return fmt.Errorf("los días van de %d en adelante, o «apagado»", accounts.MinInactiveDays)
			}
			days = n
		}
		if err := accounts.WriteInactiveDays(ctx, q, days, nil, audit.Event{ActorKind: "system"}); err != nil {
			return err
		}
		args = nil
	}
	auto, err := accounts.ReadInactiveDays(ctx, q)
	if err != nil {
		return err
	}
	days := auto
	if days == 0 {
		days = accounts.DefaultInactiveDays
	}
	switch {
	case len(args) == 0:
	case len(args) == 2 && args[0] == "--dias":
		n, err := strconv.Atoi(args[1])
		if err != nil || accounts.CheckInactiveDays(n) != nil {
			return errors.New(usoInactivas)
		}
		days = n
	default:
		return errors.New(usoInactivas)
	}
	if auto == 0 {
		fmt.Fprintln(out, "Desactivación automática: apagada.")
	} else {
		fmt.Fprintf(out, "Desactivación automática: a los %d días sin actividad.\n", auto)
	}
	list, err := cuentas.Inactivas(ctx, pool, time.Now(), days)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Sin actividad en %d días o más:\n", days)
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "USUARIO\tÚLTIMA ACTIVIDAD\tALTA\tSE QUEDA")
	for _, x := range list {
		seen, kept := "nunca", "-"
		if x.Actividad != nil {
			seen = x.Actividad.UTC().Format(time.DateOnly)
		}
		switch x.Motivo {
		case cuentas.SeQuedaPorAdministrar:
			kept = "administra la instalación"
		case cuentas.SeQuedaPorUnicaDuena:
			kept = "única dueña de una organización"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", x.Usuario, seen, x.Alta.UTC().Format(time.DateOnly), kept)
	}
	fmt.Fprintf(w, "\n%d cuentas\n", len(list))
	return w.Flush()
}
