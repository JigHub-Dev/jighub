package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/retencion"
	"jighub/internal/store"
)

// adminRetencion dice cuánto se guarda cada registro y lo cambia.
func adminRetencion(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	var names []string
	for _, c := range retencion.Clases {
		names = append(names, c.Nombre)
	}
	usage := errors.New("uso: jighub admin retencion [" + strings.Join(names, "|") + " <número>]")
	q, now := store.New(pool), time.Now()
	const dia = "2006-01-02 15:04 UTC"
	amount := func(n int, unit string) string {
		if n == 0 {
			return "para siempre"
		}
		return strconv.Itoa(n) + " " + unit
	}
	switch len(args) {
	case 0:
		for _, c := range retencion.Clases {
			a, err := retencion.Leer(ctx, q, c.Nombre)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "%-12s %s — %s", c.Nombre, amount(a.Vigente(now), c.Unidad), c.Que)
			if now.Before(a.Desde) {
				fmt.Fprintf(out, "; %s a partir del %s", amount(a.Valor, c.Unidad), a.Desde.UTC().Format(dia))
			}
			fmt.Fprintln(out)
		}
		return nil
	case 2:
	default:
		return usage
	}
	c, ok := retencion.ClaseDe(args[0])
	n, err := strconv.Atoi(args[1])
	if !ok || err != nil {
		return usage
	}
	a, err := retencion.Poner(ctx, q, c.Nombre, n, now)
	if err != nil {
		return err
	}
	if err := audit.Write(ctx, q, audit.Event{ActorKind: "person", Action: audit.RetentionChanged, ResourceKind: "instance", ResourceID: c.Nombre,
		Detail: map[string]any{"valor": a.Valor, "antes": a.Antes, "desde": a.Desde.UTC().Format(time.RFC3339), "por": "administración del servidor"}}); err != nil {
		return err
	}
	if !now.Before(a.Desde) {
		fmt.Fprintf(out, "%s: %s, desde ya.\n", c.Nombre, amount(a.Valor, c.Unidad))
		return nil
	}
	fmt.Fprintf(out, "%s: %s a partir del %s. Hasta entonces no se borra nada de más; para deshacerlo, «jighub admin retencion %s %d».\n",
		c.Nombre, amount(a.Valor, c.Unidad), a.Desde.UTC().Format(dia), c.Nombre, a.Antes)
	if c.Nombre != retencion.Auditoria {
		return nil
	}
	old, err := retencion.Vencidas(ctx, pool, a.Valor, a.Desde)
	if err != nil {
		return err
	}
	if len(old) > 0 {
		fmt.Fprintf(out, "Ese día se borrarán %d meses de auditoría, de %s a %s. Lo borrado no se recupera salvo de un respaldo: expórtalo antes desde /admin/auditoria.\n",
			len(old), old[0].Desde.Format("2006-01"), old[len(old)-1].Desde.Format("2006-01"))
	}
	return nil
}
