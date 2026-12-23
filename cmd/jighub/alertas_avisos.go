package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/salud"
	"jighub/internal/store"
)

const usoAlertas = "uso: jighub admin alertas [poner <comprobación> [--correo si|no] [--webhook si|no] [--para usuarios|todos] [--silenciar horas] | quitar <comprobación>]"

// adminAlertas enseña y cambia qué comprobaciones de salud avisan y a quién: lo mismo que la API, para cuando no se puede
// entrar en la web. El servidor en marcha lo aplica en la vuelta siguiente (un minuto).
func adminAlertas(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	switch {
	case len(args) == 0:
	case len(args) >= 2 && args[0] == "poner":
		change, err := leerCambioDeAlerta(args[2:])
		if err != nil {
			return err
		}
		if _, err := salud.CambiarAviso(ctx, pool, args[1], change, nil, time.Now()); err != nil {
			return alertaNoVale(err)
		}
		if err := anotarAlerta(ctx, pool, args[1]); err != nil {
			return err
		}
	case len(args) == 2 && args[0] == "quitar":
		if err := salud.QuitarAviso(ctx, pool, args[1]); err != nil {
			return alertaNoVale(err)
		}
		if err := anotarAlerta(ctx, pool, args[1]); err != nil {
			return err
		}
	default:
		return errors.New(usoAlertas)
	}
	list, err := salud.Avisos(ctx, pool, time.Now())
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "COMPROBACIÓN\tCORREO\tWEBHOOK\tPARA\tSILENCIADA HASTA\tQUÉ ES")
	for _, a := range list {
		to, muted := "todos", "-"
		if len(a.Para) > 0 {
			to = strings.Join(a.Para, ",")
		}
		if a.Hasta != nil {
			muted = a.Hasta.Format("2006-01-02 15:04") + " UTC"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", a.Clave, siNo(a.Correo), siNo(a.Webhook), to, muted, a.Nombre)
	}
	return w.Flush()
}

func siNo(b bool) string {
	if b {
		return "si"
	}
	return "no"
}

func leerCambioDeAlerta(args []string) (salud.Cambio, error) {
	var c salud.Cambio
	fs := flag.NewFlagSet("alertas", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	mail := fs.String("correo", "", "")
	hook := fs.String("webhook", "", "")
	to := fs.String("para", "", "")
	hours := fs.Int("silenciar", -1, "")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 || fs.NFlag() == 0 {
		return c, errors.New(usoAlertas)
	}
	for text, dst := range map[*string]**bool{mail: &c.Correo, hook: &c.Webhook} {
		switch *text {
		case "":
		case "si", "sí", "no":
			on := *text != "no"
			*dst = &on
		default:
			return c, errors.New(usoAlertas)
		}
	}
	if *to != "" {
		list := []string{}
		if *to != "todos" {
			for _, name := range strings.Split(*to, ",") {
				if name = strings.TrimSpace(name); name != "" {
					list = append(list, name)
				}
			}
		}
		c.Para = &list
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "silenciar" {
			c.Horas = hours
		}
	})
	return c, nil
}

func alertaNoVale(err error) error {
	if errors.Is(err, salud.ErrComprobacion) {
		return fmt.Errorf("no hay una comprobación con esa clave. Son: %s", salud.Claves())
	}
	return err
}

func anotarAlerta(ctx context.Context, pool *pgxpool.Pool, key string) error {
	return audit.Write(ctx, store.New(pool), audit.Event{ActorKind: "person", Action: audit.HealthAlertsChanged, ResourceKind: "instance", ResourceID: "avisos",
		Detail: map[string]any{"comprobacion": key, "por": "administración del servidor"}})
}
