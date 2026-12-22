package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/comprobar"
	"jighub/internal/config"
	"jighub/internal/jobs"
	"jighub/internal/rls"
)

const usoDiagnostico = "uso: jighub admin diagnostico > diagnostico.txt"

// ajustesVisibles son los que no dicen nada secreto y ayudan a entender la instalación. Del resto, fuera de números e
// interruptores, el informe solo dice si están puestos.
var ajustesVisibles = []string{"JIGHUB_BASE_URL", "JIGHUB_BIND", "JIGHUB_DATA_DIR", "JIGHUB_JIGD_SOCKET", "JIGHUB_JIGD_URL",
	"JIGHUB_MODE", "JIGHUB_SIGNUP", "JIGHUB_SITES_DOMAIN", "JIGHUB_SPOOL_DIR"}

var (
	nombreSecreto = regexp.MustCompile(`KEY|SECRET|PASS|TOKEN|DATABASE`)
	correoSuelto  = regexp.MustCompile(`[^\s<>"'(),;:/=]+@[^\s<>"'(),;:/]+\.[^\s<>"'(),;:/]+`)
	claveEnURL    = regexp.MustCompile(`://[^/\s"']+@`)
)

// adminDiagnostico escribe un informe para pedir ayuda: qué corre, cómo está ajustado, qué falla y qué trabajos se rindieron.
// Sin secretos, sin correos y sin nombres de personas ni de proyectos. Un fallo al mirar algo se dice y se sigue.
func adminDiagnostico(args []string, out io.Writer) error {
	if len(args) != 0 {
		return errors.New(usoDiagnostico)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var w bytes.Buffer
	fmt.Fprintf(&w, "jighub %s · %s %s/%s · %d CPU · %s\n", version, runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU(),
		time.Now().UTC().Format(time.RFC3339))
	fmt.Fprintln(&w, "\n== Ajustes del entorno")
	for _, l := range ajustesSinSecretos(os.Environ()) {
		fmt.Fprintln(&w, l)
	}
	fmt.Fprintln(&w, "\n== Comprobaciones")
	comprobar.Informe(&w, comprobaciones(ctx, ""))
	fmt.Fprintln(&w, "\n== Base de datos")
	diagnosticoBase(ctx, &w)
	_, err := io.WriteString(out, tapar(w.String()))
	return err
}

func diagnosticoBase(ctx context.Context, w io.Writer) {
	cfg, err := config.FromEnv()
	if err != nil {
		fmt.Fprintln(w, "no se mira: los ajustes no valen")
		return
	}
	pool, err := connectDB(ctx, cfg)
	if err != nil {
		fmt.Fprintf(w, "no se pudo conectar: %v\n", err)
		return
	}
	defer pool.Close()
	ctx = rls.Maintenance(ctx, "diagnóstico en la terminal")
	for _, c := range []struct{ que, sql string }{
		{"Tamaño de la base (MB)", `SELECT pg_database_size(current_database()) / 1048576`},
		{"Cuentas", `SELECT count(*) FROM users`},
		{"Organizaciones", `SELECT count(*) FROM organizations`},
		{"Proyectos", `SELECT count(*) FROM projects`},
		{"Sesiones vivas", `SELECT count(*) FROM sessions WHERE expires_at > now()`},
	} {
		var n int64
		if err := pool.QueryRow(ctx, c.sql).Scan(&n); err != nil {
			fmt.Fprintf(w, "%s: no se pudo mirar: %v\n", c.que, err)
			continue
		}
		fmt.Fprintf(w, "%s: %d\n", c.que, n)
	}
	cuentas, err := jobs.Queues(ctx, pool)
	if err != nil {
		fmt.Fprintf(w, "Colas: no se pudo mirar: %v\n", err)
		return
	}
	for _, c := range cuentas {
		fmt.Fprintf(w, "Cola %s, %s: %d (desde %s)\n", c.Queue, c.State, c.Jobs, c.Oldest.UTC().Format(time.DateTime))
	}
	fallidos, err := jobs.ListDiscarded(ctx, pool, "", colasVistos)
	if err != nil {
		fmt.Fprintf(w, "Descartados: no se pudo mirar: %v\n", err)
		return
	}
	for _, f := range fallidos {
		fmt.Fprintf(w, "Descartado %s (%s, %d intentos, %s): %s\n", f.Kind, f.Queue, f.Attempts, f.Finalized.UTC().Format(time.DateTime), f.Error)
	}
}

// ajustesSinSecretos lista las variables JIGHUB_ del entorno, ordenadas, sin el valor de las que pueden ser secretas.
func ajustesSinSecretos(entorno []string) []string {
	var out []string
	for _, e := range entorno {
		nombre, valor, _ := strings.Cut(e, "=")
		if !strings.HasPrefix(nombre, "JIGHUB_") {
			continue
		}
		_, noEsNumero := strconv.ParseInt(valor, 10, 64)
		sencillo := noEsNumero == nil && len(valor) <= 12 || slices.Contains([]string{"on", "off", "true", "false"}, valor)
		switch {
		case valor == "":
			valor = "(vacía)"
		case slices.Contains(ajustesVisibles, nombre) || sencillo && !nombreSecreto.MatchString(nombre):
		default:
			valor = "(puesta)"
		}
		out = append(out, nombre+"="+valor)
	}
	slices.Sort(out)
	return out
}

// tapar quita del informe entero las claves escritas dentro de una dirección y las direcciones de correo.
func tapar(s string) string {
	return correoSuelto.ReplaceAllString(claveEnURL.ReplaceAllString(s, "://«oculto»@"), "«correo»")
}
