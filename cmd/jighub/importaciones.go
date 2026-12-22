package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

const usoImportaciones = "uso: jighub admin importaciones [olvidar <identificador>]"

// adminImportaciones enseña lo que dejaron en jig las importaciones que no terminaron y deja cerrar el apunte.
func adminImportaciones(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	if len(args) == 0 {
		lista, err := onboarding.Leftovers(ctx, pool)
		if err != nil {
			return err
		}
		if len(lista) == 0 {
			fmt.Fprintln(out, "Ninguna importación sin terminar tiene nada apuntado en jig.")
			return nil
		}
		w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "IDENTIFICADOR\tPROYECTO EN JIG\tDESDE\tPOR QUÉ SIGUE")
		for _, l := range lista {
			why := l.Why
			if why == "" {
				why = "(aún no se ha mirado: jighub lo intenta solo)"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", l.ImportID, l.JigdProject, l.Requested.UTC().Format(time.DateOnly), why)
		}
		fmt.Fprintln(w, "\nTras mirar el proyecto en jig (y borrarlo si sobra): jighub admin importaciones olvidar <identificador>")
		return w.Flush()
	}
	if len(args) != 2 || args[0] != "olvidar" {
		return errors.New(usoImportaciones)
	}
	id, err := uuid.Parse(args[1])
	if err != nil {
		return errors.New(usoImportaciones)
	}
	name, err := onboarding.ForgetLeftover(ctx, pool, id)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Apunte quitado: deja de contar en la cuota. En jig no se ha borrado nada; si «%s» sigue allí y sobra, bórralo.\n", name)
	return audit.Write(ctx, store.New(pool), audit.Event{ActorKind: "person", Action: audit.ImportLeftoverForgotten, ResourceKind: "import",
		ResourceID: id.String(), Detail: map[string]any{"por": "administración del servidor", "proyecto_en_jig": name}})
}
