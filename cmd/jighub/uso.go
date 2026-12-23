package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/informeuso"
	"jighub/internal/quota"
)

const usoInforme = "uso: jighub admin uso [--dias <n>] [--json | --csv organizaciones|cuentas]"

// adminUso es el informe de uso de la instalación. CSV y JSON salen por la salida estándar, para guardarlos en un archivo.
func adminUso(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	days, format, section := informeuso.DefaultDays, "", ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			format = "json"
		case "--csv":
			if i++; i == len(args) {
				return errors.New(usoInforme)
			}
			format = "csv"
			switch args[i] {
			case "organizaciones":
				section = informeuso.SeccionOrgs
			case "cuentas":
				section = informeuso.SeccionCuentas
			default:
				return errors.New(usoInforme)
			}
		case "--dias":
			if i++; i == len(args) {
				return errors.New(usoInforme)
			}
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return errors.New(usoInforme)
			}
			days = n
		default:
			return errors.New(usoInforme)
		}
	}
	inf, err := informeuso.Leer(ctx, pool, days, time.Now())
	if err != nil {
		return err
	}
	switch format {
	case "json":
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(inf)
	case "csv":
		return inf.WriteCSV(out, section)
	}
	p := inf.People
	fmt.Fprintf(out, "Personas: %d (activas %d, sin actividad en %d días %d, desactivadas %d, sin haber entrado %d)\nAgentes: %d (desactivados %d)\n\n",
		p.Total, p.Active, inf.InactiveDays, p.Inactive, p.Disabled, p.NeverSeen, inf.Agents.Total, inf.Agents.Disabled)
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ORGANIZACIÓN\tMIEMBROS\tPROYECTOS\tARCHIVADOS\tCÓDIGO\tVERSIONES\tPAQUETES\tOTRO\tTOTAL")
	for _, o := range inf.Organizations {
		fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%s\t%s\t%s\t%s\t%s\n", o.Slug, o.Members, o.Projects, o.Archived,
			quota.Size(o.Code), quota.Size(o.Releases), quota.Size(o.Packages), quota.Size(o.Other), quota.Size(o.Total))
	}
	return w.Flush()
}
