package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/jobs"
)

const usoColas = "uso: jighub admin colas [--tipo <tipo>] | colas reintentar <número>... | colas reintentar --tipo <tipo>"

// Cuántos descartados se enseñan, y cuántos se reintentan de una vez por tipo.
const (
	colasVistos       = 20
	colasReintentados = 500
)

type ordenColas struct {
	reintentar bool
	tipo       string
	ids        []int64
}

func leerColas(args []string) (o ordenColas, err error) {
	mal := errors.New(usoColas)
	if len(args) > 0 && args[0] == "reintentar" {
		o.reintentar, args = true, args[1:]
	}
	if len(args) > 0 && args[0] == "--tipo" {
		if len(args) != 2 || args[1] == "" || strings.HasPrefix(args[1], "-") {
			return o, mal
		}
		o.tipo = args[1]
		return o, nil
	}
	if !o.reintentar {
		if len(args) != 0 {
			return o, mal
		}
		return o, nil
	}
	for _, a := range args {
		id, err := strconv.ParseInt(a, 10, 64)
		if err != nil || id <= 0 {
			return o, mal
		}
		o.ids = append(o.ids, id)
	}
	if len(o.ids) == 0 {
		return o, mal
	}
	return o, nil
}

// adminColas enseña cómo van las colas y los trabajos que se rindieron, y deja volver a intentarlos.
func adminColas(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	o, err := leerColas(args)
	if err != nil {
		return err
	}
	if o.reintentar {
		return reintentarColas(ctx, pool, o, out)
	}
	cuentas, err := jobs.Queues(ctx, pool)
	if err != nil {
		return err
	}
	fallidos, err := jobs.ListDiscarded(ctx, pool, o.tipo, colasVistos)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	if len(cuentas) == 0 {
		fmt.Fprintln(w, "No hay trabajos pendientes ni descartados.")
	} else {
		fmt.Fprintln(w, "COLA\tESTADO\tTRABAJOS\tDESDE")
		for _, c := range cuentas {
			fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", c.Queue, c.State, c.Jobs, c.Oldest.UTC().Format(time.DateTime))
		}
	}
	if len(fallidos) > 0 {
		fmt.Fprintf(w, "\nÚltimos descartados (hasta %d):\nNÚMERO\tTIPO\tCOLA\tINTENTOS\tCUÁNDO (UTC)\tERROR\n", colasVistos)
		for _, f := range fallidos {
			fmt.Fprintf(w, "%d\t%s\t%s\t%d\t%s\t%s\n", f.ID, f.Kind, f.Queue, f.Attempts, f.Finalized.UTC().Format(time.DateTime), f.Error)
		}
	}
	return w.Flush()
}

func reintentarColas(ctx context.Context, pool *pgxpool.Pool, o ordenColas, out io.Writer) error {
	ids := o.ids
	if o.tipo != "" {
		fallidos, err := jobs.ListDiscarded(ctx, pool, o.tipo, colasReintentados)
		if err != nil {
			return err
		}
		for _, f := range fallidos {
			ids = append(ids, f.ID)
		}
	}
	bien, mal := 0, 0
	for _, id := range ids {
		if err := jobs.Retry(ctx, pool, id); err != nil { // uno que ya tiene un gemelo en la cola no frena a los demás
			fmt.Fprintf(out, "%d: no se pudo: %v\n", id, err)
			mal++
			continue
		}
		bien++
	}
	fmt.Fprintf(out, "Trabajos puestos otra vez en la cola: %d\n", bien)
	if mal > 0 {
		return fmt.Errorf("%d trabajos no se pudieron reintentar", mal)
	}
	return nil
}
