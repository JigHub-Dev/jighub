package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/politica"
	"jighub/internal/politica/aplicar"
	"jighub/internal/store"
)

const usoTopes = "uso: jighub admin topes [visibilidad public|internal|private [--cerrar] | privado si|no | dias-token <número, 0 sin tope>]"

// adminTopes pone, afloja o enseña los topes de toda la instalación (internal/politica). Es el único sitio donde se aflojan.
// Los cierres en jig que deje apuntados los hace el servidor en marcha en unos segundos.
func adminTopes(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	change, confirm, err := parseTopes(args)
	if err != nil {
		return err
	}
	var limits politica.Limits
	if len(args) == 0 {
		if limits, err = politica.Read(ctx, store.New(pool)); err != nil {
			return err
		}
	} else {
		res, err := aplicar.Set(ctx, pool, change, aplicar.Options{Loosen: true, Confirm: confirm,
			Who: audit.Event{ActorKind: "person"}})
		var pending aplicar.NeedsConfirm
		if errors.As(err, &pending) {
			return fmt.Errorf("%w (añade --cerrar)", err)
		}
		if err != nil {
			return err
		}
		limits = res.After
		if c := res.Closed; c.Closes() {
			fmt.Fprintf(out, "Cerrado: %d proyectos, %d tableros y %d fragmentos.\n", c.Projects, c.Boards, c.Snippets)
		}
	}
	private, days := "no", "sin tope"
	if limits.PrivateMode {
		private = "sí"
	}
	if limits.MaxTokenDays > 0 {
		days = strconv.Itoa(limits.MaxTokenDays)
	}
	fmt.Fprintf(out, "Visibilidad máxima: %s\nModo privado: %s\nDías de token como mucho: %s\n", limits.MaxVisibility, private, days)
	return nil
}

// parseTopes lee los argumentos de «admin topes»; sin ninguno no cambia nada.
func parseTopes(args []string) (change aplicar.Change, confirm bool, err error) {
	bad := errors.New(usoTopes)
	if len(args) == 0 {
		return change, false, nil
	}
	if i := slices.Index(args, "--cerrar"); i >= 0 {
		confirm = true
		args = slices.Delete(slices.Clone(args), i, i+1)
	}
	if len(args) != 2 {
		return change, false, bad
	}
	switch value := args[1]; args[0] {
	case "visibilidad":
		change.MaxVisibility = &value
	case "privado":
		if value != "si" && value != "sí" && value != "no" {
			return change, false, bad
		}
		on := value != "no"
		change.PrivateMode = &on
	case "dias-token":
		n, err := strconv.Atoi(value)
		if err != nil {
			return change, false, bad
		}
		change.MaxTokenDays = &n
	default:
		return change, false, bad
	}
	return change, confirm, change.Check()
}
