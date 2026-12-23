package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/config"
	"jighub/internal/ritmo"
	"jighub/internal/store"
)

const usoLimites = "uso: jighub admin limites [poner <límite> <peticiones por minuto> | quitar <límite>]"

// adminLimites enseña y cambia los límites de peticiones: lo mismo que la API, para cuando no se puede entrar en la web. El
// servidor en marcha lo aplica en unos segundos.
func adminLimites(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, args []string, out io.Writer) error {
	switch {
	case len(args) == 0:
	case len(args) == 3 && args[0] == "poner":
		n, err := strconv.Atoi(args[2])
		if err != nil {
			return errors.New(usoLimites)
		}
		if err := ritmo.Set(ctx, pool, args[1], n, nil); err != nil {
			return limiteNoVale(err)
		}
		if err := anotarLimite(ctx, pool, args[1], &n); err != nil {
			return err
		}
	case len(args) == 2 && args[0] == "quitar":
		was, err := ritmo.Clear(ctx, pool, args[1])
		if err != nil {
			return limiteNoVale(err)
		}
		if was {
			if err := anotarLimite(ctx, pool, args[1], nil); err != nil {
				return err
			}
		}
	default:
		return errors.New(usoLimites)
	}
	overrides, err := ritmo.Read(ctx, pool)
	if err != nil {
		return err
	}
	org := 0
	if cfg.Mode == config.ModeCloud {
		org = cfg.APIOrgPerMinute
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "LÍMITE\tRIGE\tCONFIGURADO\tPUESTO\tQUÉ ES")
	for _, s := range ritmo.Statuses(ritmo.Configured(ritmo.DefaultToken, ritmo.DefaultAnon, cfg.OrgAgentsPerMinute, org), overrides) {
		put := "-"
		if s.Override != nil {
			put = porMinuto(*s.Override)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.Key, porMinuto(s.Effective), porMinuto(s.Configured), put, s.What)
	}
	return w.Flush()
}

func porMinuto(n int) string {
	if n == 0 {
		return "sin tope"
	}
	return strconv.Itoa(n)
}

func limiteNoVale(err error) error {
	if errors.Is(err, ritmo.ErrUnknown) {
		return fmt.Errorf("no hay un límite con esa clave. Son: %s", ritmo.Keys())
	}
	return err
}

func anotarLimite(ctx context.Context, pool *pgxpool.Pool, key string, n *int) error {
	detail := map[string]any{"limite": key, "por": "administración del servidor"}
	if n != nil {
		detail["por_minuto"] = *n
	}
	return audit.Write(ctx, store.New(pool), audit.Event{ActorKind: "person", Action: audit.RateLimitsChanged, ResourceKind: "instance", ResourceID: "limites", Detail: detail})
}
