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

	"jighub/internal/cuentas"
)

const usoCuentas = "uso: jighub admin cuentas [--administran] [--sin-segundo-paso] [--sin-actividad <días>] | cuentas desactivar|reactivar <usuario>"

type filtroCuentas struct {
	administran, sinSegundoPaso bool
	sinActividad                int // días; 0: sin filtrar
}

func leerCuentas(args []string) (f filtroCuentas, err error) {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--administran":
			f.administran = true
		case "--sin-segundo-paso":
			f.sinSegundoPaso = true
		case "--sin-actividad":
			if i++; i == len(args) {
				return f, errors.New(usoCuentas)
			}
			n, err := strconv.Atoi(args[i])
			if err != nil || n <= 0 || n > 36500 {
				return f, errors.New(usoCuentas)
			}
			f.sinActividad = n
		default:
			return f, errors.New(usoCuentas)
		}
	}
	return f, nil
}

type cuenta cuentas.Cuenta

// marcas resume una cuenta en palabras cortas.
func (c cuenta) marcas() string {
	var m []string
	if c.Administra {
		m = append(m, "administra")
	}
	if c.Tipo == "agent" {
		m = append(m, "agente")
	}
	if c.Desactivada {
		m = append(m, "desactivada")
	}
	if len(m) == 0 {
		return "-"
	}
	return strings.Join(m, ",")
}

// adminCuentas enseña quién puede entrar y con qué, para revisar los accesos. No escribe correos ni nombres completos.
func adminCuentas(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	if len(args) > 0 && (args[0] == "desactivar" || args[0] == "reactivar") {
		return adminCuentaEstado(ctx, pool, args, out) // cuentas_estado.go
	}
	f, err := leerCuentas(args)
	if err != nil {
		return err
	}
	todas, err := cuentas.Listar(ctx, pool, cuentas.Filtro{Administran: f.administran, SinSegundoPaso: f.sinSegundoPaso, SinActividad: f.sinActividad}, time.Now())
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "USUARIO\tCUENTA\tCÓDIGO\tPASSKEYS\tENTRADAS\tSESIONES\tTOKENS\tÚLTIMA ACTIVIDAD")
	n := 0
	for _, fila := range todas {
		c := cuenta(fila)
		visto, totp := "nunca", "no"
		if c.Actividad != nil {
			visto = c.Actividad.UTC().Format(time.DateOnly)
		}
		if c.Totp {
			totp = "sí"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%d\t%d\t%d\t%s\n", c.Usuario, c.marcas(), totp, c.Passkeys, c.Entradas, c.Sesiones, c.Keys, visto)
		n++
	}
	fmt.Fprintf(w, "\n%d cuentas\n", n)
	return w.Flush()
}
