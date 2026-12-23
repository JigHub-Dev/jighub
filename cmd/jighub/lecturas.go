package main

// «jighub admin lecturas encender|apagar»: «Clonar sin cuenta» sin navegador, lo mismo que el botón de /admin. Lo de jigd y su
// proxy lo aplica después el guion del servidor («lecturas encender|apagar» hace las dos cosas).

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
)

const usoLecturas = "uso: jighub admin lecturas encender|apagar"

func adminLecturas(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, args []string, out io.Writer) error {
	if len(args) != 1 || (args[0] != "encender" && args[0] != "apagar") {
		return errors.New(usoLecturas)
	}
	jd, err := jigdDeOrden(cfg, pool)
	if err != nil {
		return err
	}
	jd.WaitFor(jigd.DefaultWait)
	return ponerLecturas(ctx, pool, web.JigdSink(jd), args[0] == "encender", out)
}

// ponerLecturas mueve el interruptor. Lo que jig no confirme queda apuntado y lo reintenta el servidor en marcha, como con el
// botón: no es un fallo de la orden.
func ponerLecturas(ctx context.Context, pool *pgxpool.Pool, sink accounts.VisibilitySink, on bool, out io.Writer) error {
	s := accounts.New(pool, authz.New(store.New(pool)))
	s.Sink = sink
	pending, err := s.SetPublicReadsFromServer(ctx, on)
	if err != nil {
		return err
	}
	msg := "Clonar sin cuenta: apagado en jighub."
	if on {
		msg = "Clonar sin cuenta: encendido en jighub."
	}
	fmt.Fprintln(out, msg)
	if pending > 0 {
		fmt.Fprintf(out, "jig no confirmó %d proyecto(s); el servidor lo reintenta solo en unos segundos.\n", pending)
	}
	return nil
}
