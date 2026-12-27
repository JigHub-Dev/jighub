package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/comprobar"
	"jighub/internal/config"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/obs"
	"jighub/internal/rls"
	"jighub/internal/textos"
)

const usoDiagnostico = "uso: jighub admin diagnostico > diagnostico.txt"

// ajustesVisibles son los que no dicen nada secreto y ayudan a entender la instalación. Del resto, fuera de números e
// interruptores, el informe solo dice si están puestos.
var ajustesVisibles = []string{"JIGHUB_BASE_URL", "JIGHUB_BIND", "JIGHUB_DATA_DIR", "JIGHUB_JIGD_SOCKET", "JIGHUB_JIGD_URL",
	"JIGHUB_MODE", "JIGHUB_SIGNUP", "JIGHUB_SITES_DOMAIN", "JIGHUB_SPOOL_DIR"}

var (
	nombreSecreto   = regexp.MustCompile(`KEY|SECRET|PASS|TOKEN|DATABASE`)
	nombreSensible  = regexp.MustCompile(`KEY|SECRET|PASS|TOKEN|DATABASE|WEBHOOK`)
	correoSuelto    = regexp.MustCompile(`[^\s<>"'(),;:/=]+@[^\s<>"'(),;:/]+\.[^\s<>"'(),;:/]+`)
	claveEnURL      = regexp.MustCompile(`://[^/\s"']+@`)
	claveSuelta     = regexp.MustCompile(`(?i)\b(password|passwd|secret|token|api_?key)=("[^"]*"|'[^']*'|[^\s&"']+)`)
	tokenDeJighub   = regexp.MustCompile(`\bjh_[a-z]+_[A-Za-z0-9_\-]{8,}`)
	carpetaPersonal = regexp.MustCompile(`/(home|Users)/[^/\s"':]+`)
)

// adminDiagnostico escribe el informe de soporte en la terminal.
func adminDiagnostico(args []string, out io.Writer) error {
	if len(args) != 0 {
		return errors.New(usoDiagnostico)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, err := io.WriteString(out, informeSoporte(idioma.Con(ctx, string(idioma.ES)), nil, nil))
	return err
}

// informeSoporte es el informe para pedir ayuda: qué corre, cómo está ajustado, qué falla y qué trabajos se rindieron. Sin
// secretos, sin correos y sin nombres de personas ni de proyectos. Un fallo al mirar algo se dice y se sigue. Dice lo mismo en
// la terminal, en /admin, en la API, en MCP y en jh, en el idioma de ctx. Con pool y jd nil (la terminal) abre los suyos.
func informeSoporte(ctx context.Context, pool *pgxpool.Pool, jd *jigd.Client) string {
	var w bytes.Buffer
	fmt.Fprintf(&w, "jighub %s · %s %s/%s · %d CPU · %s\n", version, runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU(),
		time.Now().UTC().Format(time.RFC3339))
	fmt.Fprintln(&w, textos.DiagCabecera.T(ctx))
	fmt.Fprintln(&w, "\n"+textos.DiagTituloAjustes.T(ctx))
	for _, l := range ajustesSinSecretos(ctx, os.Environ()) {
		fmt.Fprintln(&w, l)
	}
	fmt.Fprintln(&w, "\n"+textos.DiagTituloChequeos.T(ctx))
	comprobar.InformeEn(ctx, &w, comprobaciones(ctx, pool, ""))
	fmt.Fprintln(&w, "\n"+textos.DiagTituloBase.T(ctx))
	diagnosticoBase(ctx, pool, &w)
	espacioDe(ctx, &w, pool, jd)
	diagnosticoRegistro(ctx, &w, obs.Recent(), pool != nil)
	return tapar(w.String(), os.Environ())
}

// espacioDe mide lo que ocupa sitio con lo que haya: sin ajustes válidos no se sabe dónde mirar.
func espacioDe(ctx context.Context, w io.Writer, pool *pgxpool.Pool, jd *jigd.Client) {
	cfg, err := config.FromEnv()
	if err != nil {
		return // ya lo dice la comprobación de los ajustes
	}
	ctx = rls.Maintenance(ctx, "informe de soporte")
	if pool == nil {
		if propio, err := connectDB(ctx, cfg); err == nil {
			defer propio.Close()
			pool = propio
		}
	}
	if jd == nil && (pool != nil || cfg.JigdURL == "") {
		jd, _ = jigdDeOrden(cfg, pool) // si falla, la comprobación de jigd ya lo dice
	}
	diagnosticoEspacio(ctx, w, cfg.DataDir, pool, jd)
}

// diagnosticoRegistro pone los avisos y errores recientes del servidor: solo el texto fijo de cada mensaje. Desde la terminal
// (sin servidor) no hay ninguno que enseñar.
func diagnosticoRegistro(ctx context.Context, w io.Writer, recientes []obs.Reciente, delServidor bool) {
	fmt.Fprintln(w, "\n"+textos.DiagTituloRegistro.T(ctx))
	switch {
	case !delServidor:
		fmt.Fprintln(w, textos.DiagRegistroTerminal.T(ctx))
		return
	case len(recientes) == 0:
		fmt.Fprintln(w, textos.DiagRegistroNinguno.T(ctx))
		return
	}
	for _, r := range recientes {
		fmt.Fprintf(w, "%s: %s\n", textos.DiagRegistroLinea.T(ctx, r.Level.String(), r.Count, r.Last.UTC().Format(time.DateTime)), r.Message)
	}
}

func diagnosticoBase(ctx context.Context, pool *pgxpool.Pool, w io.Writer) {
	if pool == nil {
		cfg, err := config.FromEnv()
		if err != nil {
			fmt.Fprintln(w, textos.DiagBaseAjustesMal.T(ctx))
			return
		}
		if pool, err = connectDB(ctx, cfg); err != nil {
			fmt.Fprintln(w, textos.DiagBaseNoConecta.T(ctx, idioma.Mensaje(ctx, err)))
			return
		}
		defer pool.Close()
	}
	ctx = rls.Maintenance(ctx, "informe de soporte")
	for _, c := range []struct {
		que idioma.Texto
		sql string
	}{
		{textos.DiagBaseTamano, `SELECT pg_database_size(current_database()) / 1048576`},
		{textos.DiagNomCuentas, `SELECT count(*) FROM users`},
		{textos.DiagBaseOrgs, `SELECT count(*) FROM organizations`},
		{textos.DiagBaseProyectos, `SELECT count(*) FROM projects`},
		{textos.DiagBaseSesiones, `SELECT count(*) FROM sessions WHERE expires_at > now()`},
	} {
		var n int64
		if err := pool.QueryRow(ctx, c.sql).Scan(&n); err != nil {
			fmt.Fprintf(w, "%s: %s\n", c.que.T(ctx), textos.DiagNoSeMiro.T(ctx, idioma.Mensaje(ctx, err)))
			continue
		}
		fmt.Fprintf(w, "%s: %d\n", c.que.T(ctx), n)
	}
	diagnosticoAlertas(ctx, pool, w) // diagnostico_alertas.go
	cuentas, err := jobs.Queues(ctx, pool)
	if err != nil {
		fmt.Fprintln(w, textos.DiagColasNoSeMiro.T(ctx, idioma.Mensaje(ctx, err)))
		return
	}
	for _, c := range cuentas {
		fmt.Fprintln(w, textos.DiagCola.T(ctx, fmt.Sprintf("%s, %s", c.Queue, c.State), int(c.Jobs), c.Oldest.UTC().Format(time.DateTime)))
	}
	fallidos, err := jobs.ListDiscarded(ctx, pool, "", colasVistos)
	if err != nil {
		fmt.Fprintln(w, textos.DiagDescartadosNoMiro.T(ctx, idioma.Mensaje(ctx, err)))
		return
	}
	// El texto del error no va: puede nombrar proyectos o personas. Se lee en el servidor con «jighub admin colas».
	for _, f := range fallidos {
		fmt.Fprintln(w, textos.DiagDescartado.T(ctx, f.Kind, f.Queue, textos.DiagIntentos.T(ctx, int(f.Attempts))+", "+f.Finalized.UTC().Format(time.DateTime)))
	}
}

// ajustesSinSecretos lista las variables JIGHUB_ del entorno, ordenadas, sin el valor de las que pueden ser secretas.
func ajustesSinSecretos(ctx context.Context, entorno []string) []string {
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
			valor = textos.DiagAjusteVacio.T(ctx)
		case slices.Contains(ajustesVisibles, nombre) || sencillo && !nombreSecreto.MatchString(nombre):
		default:
			valor = textos.DiagAjustePuesto.T(ctx)
		}
		out = append(out, nombre+"="+valor)
	}
	slices.Sort(out)
	return out
}

// tapar es la segunda red, sobre el informe entero: ningún valor de una variable secreta del entorno aunque un error lo
// repita, ni claves escritas en una dirección o como «password=», ni tokens, correos o nombres de carpetas personales.
func tapar(s string, entorno []string) string {
	for _, v := range valoresSecretos(entorno) {
		s = strings.ReplaceAll(s, v, "«oculto»")
	}
	s = claveEnURL.ReplaceAllString(s, "://«oculto»@")
	s = claveSuelta.ReplaceAllString(s, "$1=«oculto»")
	s = tokenDeJighub.ReplaceAllString(s, "«token»")
	s = correoSuelto.ReplaceAllString(s, "«correo»")
	return carpetaPersonal.ReplaceAllString(s, "/$1/«usuario»")
}

// valoresSecretos saca del entorno lo que no puede salir: las variables que por su nombre son secretas y la contraseña de
// cualquier dirección. De más largo a más corto, para que uno no deje a medias a otro.
func valoresSecretos(entorno []string) []string {
	const minimo = 6 // más corto, taparía palabras corrientes del informe
	var out []string
	for _, e := range entorno {
		nombre, valor, _ := strings.Cut(e, "=")
		if nombreSensible.MatchString(nombre) && len(valor) >= minimo {
			out = append(out, valor)
		}
		if u, err := url.Parse(valor); err == nil && u.User != nil {
			if clave, hay := u.User.Password(); hay && len(clave) >= minimo {
				out = append(out, clave)
			}
		}
	}
	slices.SortFunc(out, func(a, b string) int { return len(b) - len(a) })
	return out
}
