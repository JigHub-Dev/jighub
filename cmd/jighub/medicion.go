package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/informeuso"
	"jighub/internal/quota"
)

const usoMedicion = "uso: jighub admin medicion [--mes AAAA-MM] [--json | --csv]"

// adminMedicion saca la medición de uso de un mes, para facturar fuera de jighub. CSV y JSON salen por la salida estándar.
// Antes toma la foto de hoy de quien no la tenga, para que sirva también con el servidor apagado.
func adminMedicion(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	text, format := "", ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			format = "json"
		case "--csv":
			format = "csv"
		case "--mes":
			if i++; i == len(args) {
				return errors.New(usoMedicion)
			}
			text = args[i]
		default:
			return errors.New(usoMedicion)
		}
	}
	now := time.Now()
	month, err := informeuso.ParseMes(text, now)
	if err != nil {
		return err
	}
	if _, err := informeuso.Medir(ctx, pool, now); err != nil {
		return err
	}
	m, err := informeuso.Mes(ctx, pool, month, now)
	if err != nil {
		return err
	}
	switch format {
	case "json":
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(m)
	case "csv":
		return m.WriteCSV(out)
	}
	state := "en curso"
	if m.Complete {
		state = "terminado"
	}
	fmt.Fprintf(out, "Mes %s (%s, UTC)\n\n", m.Month, state)
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ORGANIZACIÓN\tPLAN\tDÍAS\tMIEMBROS\tAGENTES\tPROYECTOS\tESPACIO MÁXIMO\tESPACIO MEDIO\tEJECUCIONES")
	for _, u := range m.Organizations {
		fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%d\t%d\t%s\t%s\t%d\n", u.Slug, u.Plan, u.Days, u.MembersPeak, u.AgentsPeak,
			u.ProjectsPeak, quota.Size(u.StoragePeak), quota.Size(u.StorageAverage), u.Runs)
	}
	return w.Flush()
}
