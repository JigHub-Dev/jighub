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
)

const usoCuentas = "uso: jighub admin cuentas [--administran] [--sin-segundo-paso] [--sin-actividad <días>]"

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

type cuenta struct {
	Usuario, Tipo                      string
	Administra, Desactivada, Totp      bool
	Passkeys, Entradas, Sesiones, Keys int64
	Actividad                          *time.Time // lo último visto: una sesión, un token o una passkey
}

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
	f, err := leerCuentas(args)
	if err != nil {
		return err
	}
	rows, err := pool.Query(ctx, `SELECT handle, kind, is_instance_admin, disabled_at IS NOT NULL,
		EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = u.id AND t.confirmed_at IS NOT NULL),
		(SELECT count(*) FROM webauthn_credentials w WHERE w.user_id = u.id),
		(SELECT count(*) FROM identities i WHERE i.user_id = u.id),
		(SELECT count(*) FROM sessions s WHERE s.user_id = u.id AND s.expires_at > now()),
		(SELECT count(*) FROM api_tokens k WHERE k.user_id = u.id AND k.revoked_at IS NULL AND k.expires_at > now()),
		greatest((SELECT max(last_seen_at) FROM sessions s WHERE s.user_id = u.id),
			(SELECT max(last_used_at) FROM api_tokens k WHERE k.user_id = u.id),
			(SELECT max(last_used_at) FROM webauthn_credentials w WHERE w.user_id = u.id))
		FROM users u
		WHERE u.deleted_at IS NULL
			AND (NOT $1 OR u.is_instance_admin)
			-- Segundo paso: una passkey ya lo es; a un agente no se le pide.
			AND (NOT $2 OR (u.kind = 'person' AND NOT EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = u.id AND t.confirmed_at IS NOT NULL)
				AND NOT EXISTS (SELECT 1 FROM webauthn_credentials w WHERE w.user_id = u.id)))
		ORDER BY handle`, f.administran, f.sinSegundoPaso)
	if err != nil {
		return err
	}
	todas, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cuenta])
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "USUARIO\tCUENTA\tCÓDIGO\tPASSKEYS\tENTRADAS\tSESIONES\tTOKENS\tÚLTIMA ACTIVIDAD")
	n := 0
	for _, c := range todas {
		if f.sinActividad > 0 && c.Actividad != nil && time.Since(*c.Actividad) < time.Duration(f.sinActividad)*24*time.Hour {
			continue
		}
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
