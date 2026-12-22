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
	"jighub/internal/aviso"
	"jighub/internal/mantenimiento"
	"jighub/internal/store"
)

const usoMantenimiento = "uso: jighub admin mantenimiento [activar [aviso] | quitar]"

// adminMantenimiento pone o quita el modo de solo lectura; sin argumentos dice cómo está.
func adminMantenimiento(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	note := func(action string) error {
		return audit.Write(ctx, store.New(pool), audit.Event{ActorKind: "person", Action: action, ResourceKind: "instance",
			Detail: map[string]any{"por": "administración del servidor"}})
	}
	switch {
	case len(args) == 0:
		message, on, err := mantenimiento.Read(ctx, pool)
		if err != nil {
			return err
		}
		if !on {
			fmt.Fprintln(out, "Mantenimiento: apagado.")
			return nil
		}
		fmt.Fprintf(out, "Mantenimiento: ENCENDIDO (solo lectura). Aviso: %s\n", message)
		return nil
	case args[0] == "activar":
		message, err := mantenimiento.Enable(ctx, pool, strings.Join(args[1:], " "))
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Solo lectura en unos segundos. Aviso: %s\nLos trabajos de fondo y los ejecutores que hablan con jigd siguen.\n", message)
		return note(audit.MaintenanceOn)
	case args[0] == "quitar" && len(args) == 1:
		was, err := mantenimiento.Disable(ctx, pool)
		if err != nil {
			return err
		}
		if !was {
			fmt.Fprintln(out, "No estaba puesto.")
			return nil
		}
		fmt.Fprintln(out, "Mantenimiento quitado: en unos segundos se vuelve a poder escribir.")
		return note(audit.MaintenanceOff)
	}
	return errors.New(usoMantenimiento)
}

const usoAviso = "uso: jighub admin aviso [poner [--horas N] <texto> | quitar]"

// avisoHoras es lo que dura un aviso puesto desde el servidor si no se dice otra cosa.
const avisoHoras = 24

// adminAviso publica desde ya o quita el aviso de la instalación (el de /admin/aviso); sin argumentos dice cuál hay.
func adminAviso(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	note := func(action string, detail map[string]any) error {
		detail["por"] = "administración del servidor"
		return audit.Write(ctx, store.New(pool), audit.Event{ActorKind: "person", Action: action, ResourceKind: "instance", Detail: detail})
	}
	switch {
	case len(args) == 0:
		a, ok, err := aviso.Read(ctx, pool)
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintln(out, "No hay aviso puesto.")
			return nil
		}
		fmt.Fprintf(out, "Aviso: %s\nDesde %s hasta %s (UTC).\n", a.Text, a.Starts.UTC().Format("2006-01-02 15:04"), a.Ends.UTC().Format("2006-01-02 15:04"))
		return nil
	case args[0] == "poner":
		hours, words := avisoHoras, args[1:]
		if len(words) >= 2 && words[0] == "--horas" {
			n, err := strconv.Atoi(words[1])
			if err != nil || n < 1 || n > 24*365 {
				return errors.New(usoAviso)
			}
			hours, words = n, words[2:]
		}
		if len(words) == 0 {
			return errors.New(usoAviso)
		}
		now := time.Now()
		ends := now.Add(time.Duration(hours) * time.Hour)
		text, err := aviso.Check(strings.Join(words, " "), now, ends, now)
		if err != nil {
			return err
		}
		if _, err := aviso.Put(ctx, pool, aviso.Announcement{Text: text, Starts: now, Ends: ends}, nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "En unos segundos se ve en todas las páginas, durante %d h: %s\n", hours, text)
		return note(audit.NoticeSet, map[string]any{"aviso": text, "hasta": ends.UTC().Format(time.RFC3339)})
	case args[0] == "quitar" && len(args) == 1:
		was, err := aviso.Clear(ctx, pool)
		if err != nil {
			return err
		}
		if !was {
			fmt.Fprintln(out, "No había aviso.")
			return nil
		}
		fmt.Fprintln(out, "Aviso quitado.")
		return note(audit.NoticeCleared, map[string]any{})
	}
	return errors.New(usoAviso)
}
