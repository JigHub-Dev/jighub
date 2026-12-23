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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/config"
	"jighub/internal/espacio"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

const usoCuotas = "uso: jighub admin cuotas [<organización> [fijar <recurso> <n|ilimitado> [--nota <texto>] | quitar <recurso> | plan <clave>]]"

// adminCuotas enseña y cambia las cuotas de una organización (modo cloud): lo mismo que «Límites a mano» en la web y la API.
func adminCuotas(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, args []string, out io.Writer) error {
	qs := quota.New(pool, cfg.Mode == config.ModeCloud)
	qs.StorageBaseMB, qs.MergedFreeMB = cfg.OwnerStorageMB, cfg.MergedFreeMB
	// Con jig a mano el espacio sale medido; sin él, solo lo que la base tiene anotado.
	if jd, err := jigdDeOrden(cfg, pool); err == nil {
		espacio.New(pool, jd, qs)
	}
	q := store.New(pool)
	if len(args) == 0 {
		return listarExcepciones(ctx, q, out)
	}
	org, err := q.GetOrgBySlug(ctx, args[0])
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("no hay ninguna organización «%s»", args[0])
	}
	if err != nil {
		return err
	}
	if len(args) > 1 {
		if err := cambiarCuota(rls.WithOrg(ctx, org.ID), qs, org, args[1:]); err != nil {
			return err
		}
	}
	return ensenarCuotas(ctx, qs, org, out)
}

func cambiarCuota(ctx context.Context, qs *quota.Service, org store.Organization, args []string) error {
	who := audit.Event{ActorKind: "person"}
	var change func(q *store.Queries) error
	switch {
	case args[0] == "fijar" && (len(args) == 3 || len(args) == 5 && args[3] == "--nota"):
		value, err := quota.ParseLimit(args[2])
		if err != nil {
			return err
		}
		note := ""
		if len(args) == 5 {
			note = args[4]
		}
		change = func(q *store.Queries) error {
			return quota.SetLimit(ctx, q, org, quota.Resource(args[1]), value, note, nil, who)
		}
	case args[0] == "quitar" && len(args) == 2:
		change = func(q *store.Queries) error { return quota.ClearLimit(ctx, q, org, quota.Resource(args[1]), who) }
	case args[0] == "plan" && len(args) == 2:
		change = func(q *store.Queries) error {
			_, err := qs.SetPlan(ctx, q, org, args[1], time.Now(), who)
			return err
		}
	default:
		return errors.New(usoCuotas)
	}
	return qs.Change(ctx, org.ID, change)
}

func limiteTexto(v *int) string {
	if v == nil {
		return "sin límite"
	}
	return strconv.Itoa(*v)
}

func ensenarCuotas(ctx context.Context, qs *quota.Service, org store.Organization, out io.Writer) error {
	v, err := qs.View(ctx, org.ID)
	if err != nil {
		return err
	}
	keys := make([]string, len(v.Plans))
	for i, p := range v.Plans {
		keys[i] = p.Key
	}
	fmt.Fprintf(out, "%s: plan %s\nPlanes: %s\n", org.Slug, v.Summary.Plan.Key, strings.Join(keys, ", "))
	if !v.Summary.Enforced {
		fmt.Fprintln(out, "Instalación de una sola empresa: nada se limita.")
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "RECURSO\tUSADO\tLÍMITE\tDEL PLAN\tEXCEPCIÓN")
	for _, ln := range v.Summary.Lines {
		mark := ""
		for _, e := range v.Exceptions {
			if e.Resource == ln.Resource {
				mark = "sí"
				if e.Note != "" {
					mark = "sí: " + strings.Join(strings.Fields(e.Note), " ")
				}
			}
		}
		if ln.Over {
			mark = strings.TrimSpace("sobre la cuota " + mark)
		}
		fmt.Fprintf(w, "%s\t%d\t%s\t%s\t%s\n", ln.Resource, ln.Used, limiteTexto(ln.Limit), limiteTexto(qs.LimitOf(v.Summary.Plan, ln.Resource)), mark)
	}
	return w.Flush()
}

func listarExcepciones(ctx context.Context, q *store.Queries, out io.Writer) error {
	rows, err := q.ListAllQuotaOverrides(ctx)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		fmt.Fprintln(out, "Ninguna organización tiene excepciones: a todas les rige su plan.")
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ORGANIZACIÓN\tRECURSO\tLÍMITE\tDESDE\tNOTA")
	for _, r := range rows {
		limit := "sin límite"
		if r.LimitValue != nil {
			limit = strconv.Itoa(int(*r.LimitValue))
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.OrgSlug, r.Resource, limit, r.UpdatedAt.Time.UTC().Format("2006-01-02"), strings.Join(strings.Fields(r.Note), " "))
	}
	return w.Flush()
}
