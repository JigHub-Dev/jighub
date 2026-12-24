package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/auth"
	"jighub/internal/comprobar"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/notify"
	"jighub/internal/novedad"
	"jighub/internal/rls"
	"jighub/internal/salud"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

const usoComprobar = "uso: jighub admin comprobar [--correo destino@ejemplo.com] [--webhook]"

// plazoComprobar acota cada comprobación que sale a la red.
const plazoComprobar = 15 * time.Second

// adminComprobar revisa la instalación y sale con error si algo está mal. A diferencia de las demás órdenes de «admin», no
// se detiene en el primer fallo: un ajuste o una base rotos son justo lo que tiene que contar.
func adminComprobar(args []string, w io.Writer) error {
	f := flag.NewFlagSet("comprobar", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	destino := f.String("correo", "", "manda un correo de prueba a esta dirección")
	webhook := f.Bool("webhook", false, "manda un aviso de prueba a JIGHUB_ALERT_WEBHOOK_URL")
	if err := f.Parse(args); err != nil || f.NArg() > 0 {
		return errors.New(usoComprobar)
	}
	rs := comprobaciones(context.Background(), nil, *destino)
	if *webhook {
		rs = append(rs, comprobarWebhook(context.Background()))
	}
	mal := comprobar.Informe(w, rs)
	if mal > 0 {
		return fmt.Errorf("comprobaciones que fallan: %d", mal)
	}
	return nil
}

// comprobaciones mira la instalación. Con pool nil abre (y cierra) su propia conexión; el servidor le pasa la suya.
func comprobaciones(ctx context.Context, pool *pgxpool.Pool, destino string) []comprobar.Resultado {
	cfg, err := config.FromEnv()
	if err != nil {
		return []comprobar.Resultado{{Estado: comprobar.Mal, Nombre: "Ajustes", Detalle: err.Error(),
			Remedio: "corrige esa variable: sin ajustes válidos jighub no arranca y no se puede mirar lo demás"}}
	}
	correo := notify.MailFromEnv(cfg.BaseURL)
	rs := comprobar.Ajustes(cfg, correo)
	rs = append(rs, comprobar.Claves(cfg.SecretKey, cfg.DataDir))
	if os.Geteuid() == 0 {
		rs = append(rs, comprobar.Resultado{Estado: comprobar.Aviso, Nombre: "Permisos",
			Detalle: "se ejecuta como root: que aquí se pueda escribir no dice que el servicio pueda",
			Remedio: "repítelo con el usuario de jighub"})
	}
	rs = append(rs, comprobar.Carpeta("Carpeta de datos", cfg.DataDir), comprobar.Carpeta("Carpeta de recepción", cfg.SpoolDir),
		comprobar.Disco(cfg.DataDir))
	b := web.ReadBackups(time.Now())
	rs = append(rs, comprobar.Respaldos(b.Known, b.Last, b.Late, b.Failed, b.RestoreFailed))
	if cfg.UpdateCheckURL == "" { // con consulta de versiones, la línea sale de la base (comprobarVersion)
		rs = append(rs, comprobar.Version(version, "", "", false))
	}
	rs = append(rs, comprobarBase(ctx, cfg, pool)...)
	if cfg.OSV { // el disco de PostgreSQL no se ve desde aquí: se dice lo que hace falta
		rs = append(rs, comprobar.Resultado{Estado: comprobar.Bien, Nombre: "Base de fallos (OSV)",
			Detalle: fmt.Sprintf("en el disco de PostgreSQL deben quedar 2 GiB libres; sus tablas paran en %d MB (JIGHUB_OSV_DB_MAX_MB)", cfg.OSVDBMaxMB)})
	}

	red, cancel := context.WithTimeout(ctx, plazoComprobar)
	defer cancel()
	if err := cfg.ExigeJigd(); err != nil {
		rs = append(rs, comprobar.Jigd("(sin dirección)", err))
	} else if cfg.JigdURL != "" {
		rs = append(rs, comprobar.JigdRed(red, cfg.JigdURL, cfg.JigdCAFile))
	} else {
		rs = append(rs, comprobar.Jigd(cfg.JigdSocket, jigd.New(cfg.JigdSocket).Call(red, "ping", nil, nil)))
	}
	rs = append(rs, comprobar.Correo(correo, destino)...)
	if !comprobar.EsLocal(cfg.BaseURL) {
		rs = append(rs, comprobar.JigDesdeFuera(cfg.JigdRemoteURL()))
		web, cancel := context.WithTimeout(ctx, plazoComprobar)
		defer cancel()
		rs = append(rs, comprobar.Direccion(web, http.DefaultClient, cfg.BaseURL))
	}
	return rs
}

// comprobarWebhook manda un aviso de prueba. No dice la dirección: suele llevar un token.
func comprobarWebhook(ctx context.Context) comprobar.Resultado {
	r := comprobar.Resultado{Nombre: "Webhook de avisos", Detalle: "aviso de prueba entregado"}
	cfg, err := config.FromEnv()
	switch {
	case err != nil:
		r.Estado, r.Detalle = comprobar.Mal, err.Error()
	case cfg.AlertWebhookURL == "":
		r.Estado, r.Detalle, r.Remedio = comprobar.Mal, "no hay dirección", "define JIGHUB_ALERT_WEBHOOK_URL"
	default:
		ctx, cancel := context.WithTimeout(ctx, plazoComprobar)
		defer cancel()
		if err := salud.Webhook(cfg.AlertWebhookURL)(ctx, "prueba", "jighub: aviso de prueba", "Si lees esto, los avisos de la instalación llegan aquí."); err != nil {
			r.Estado, r.Detalle, r.Remedio = comprobar.Mal, err.Error(), "revisa JIGHUB_ALERT_WEBHOOK_URL y que este equipo llegue a ella"
		}
	}
	return r
}

// comprobarBase conecta, mira versión, migraciones, aislamiento (en la nube) y si hay cuentas. No migra.
func comprobarBase(ctx context.Context, cfg config.Config, pool *pgxpool.Pool) []comprobar.Resultado {
	ctx, cancel := context.WithTimeout(rls.Maintenance(ctx, "comprobación de la instalación"), plazoComprobar)
	defer cancel()
	mal := func(nombre string, err error, remedio string) comprobar.Resultado {
		return comprobar.Resultado{Estado: comprobar.Mal, Nombre: nombre, Detalle: db.Explain(err).Error(), Remedio: remedio}
	}
	const sinBase = "mira que PostgreSQL esté en marcha y que JIGHUB_DATABASE_URL sea correcta"
	if pool == nil {
		propio, err := connectDB(ctx, cfg)
		if err != nil {
			return []comprobar.Resultado{mal("Base de datos", err, sinBase)}
		}
		defer propio.Close()
		pool = propio
	}
	var servidor int
	if err := pool.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&servidor); err != nil {
		return []comprobar.Resultado{mal("Base de datos", err, sinBase)}
	}
	rs := []comprobar.Resultado{comprobar.Postgres(servidor)}
	p, err := db.MigracionesPendientes(ctx, pool)
	if err != nil {
		return append(rs, mal("Migraciones", err, "mira que el usuario de la base pueda leer su esquema"))
	}
	rs = append(rs, comprobar.Migraciones(p))
	if p.BaseVacia {
		return rs
	}
	if cfg.Mode == config.ModeCloud && len(p.Goose)+len(p.River) == 0 {
		if err := db.VerifyCloud(ctx, pool); err != nil {
			return append(rs, mal("Aislamiento entre organizaciones", err, "jighub no arranca así en la nube: docs/CUENTAS-Y-PERMISOS.md"))
		}
		if r, hay := comprobarDescuadres(ctx, pool); hay {
			rs = append(rs, r)
		}
	}
	if cfg.SitesDomain == "" && len(p.Goose)+len(p.River) == 0 {
		var encendidos int64
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM project_sites WHERE enabled").Scan(&encendidos); err != nil {
			return append(rs, mal("Sitios", err, "aplica las migraciones pendientes"))
		}
		rs = append(rs, comprobar.Sitios(cfg.SitesDomain, encendidos)...)
	}
	if err := auth.CheckWayIn(ctx, store.New(pool), cfg.BaseURL, cfg.GitHub.Enabled(), cfg.Google.Enabled(), cfg.Mode == config.ModeCloud); errors.Is(err, auth.ErrSinFormaDeEntrar) {
		rs = append(rs, mal("Forma de entrar", err, "pon un nombre en JIGHUB_BASE_URL o configura GitHub: así jighub no arranca"))
	} else if err != nil {
		rs = append(rs, mal("Forma de entrar", err, "aplica las migraciones pendientes"))
	}
	cuentas, err := store.New(pool).CountUsers(ctx)
	if err != nil {
		return append(rs, mal("Cuentas", err, "aplica las migraciones pendientes"))
	}
	if cfg.UpdateCheckURL != "" {
		rs = append(rs, comprobarVersion(ctx, pool))
	}
	rs = append(rs, comprobarFuncionamiento(ctx, pool, cuentas)...)
	return append(rs, comprobar.Dueno(cuentas))
}

// comprobarDescuadres avisa de las filas que quedaron con una organización distinta de la de su fila padre o su proyecto.
func comprobarDescuadres(ctx context.Context, pool *pgxpool.Pool) (comprobar.Resultado, bool) {
	r := comprobar.Resultado{Estado: comprobar.Aviso, Nombre: "Organización de las filas", Remedio: "revísalas a mano: docs/CUENTAS-Y-PERMISOS.md"}
	d, err := db.Descuadres(ctx, pool)
	if err != nil {
		r.Detalle = "no se pudo comprobar: " + err.Error()
		return r, true
	}
	var tablas []string
	for _, t := range d {
		tablas = append(tablas, fmt.Sprintf("%s (%d)", t.Tabla, t.Filas))
	}
	r.Detalle = "no coinciden con la de su fila padre o su proyecto: " + strings.Join(tablas, ", ")
	return r, len(tablas) > 0
}

// comprobarVersion dice lo último que se supo de la versión publicada; no pregunta nada fuera.
func comprobarVersion(ctx context.Context, pool *pgxpool.Pool) comprobar.Resultado {
	s, err := novedad.Read(ctx, pool)
	if err != nil {
		return comprobar.Resultado{Estado: comprobar.Aviso, Nombre: "Versión", Detalle: "corre " + version + "; la publicada no se pudo leer: " + err.Error(),
			Remedio: "aplica las migraciones pendientes"}
	}
	return comprobar.Version(version, s.Version, s.Notes, novedad.Newer(version, s.Version))
}

// comprobarFuncionamiento mira la clave de firma y los trabajos descartados. En una instalación sin cuentas no hay nada que mirar.
func comprobarFuncionamiento(ctx context.Context, pool *pgxpool.Pool, cuentas int64) []comprobar.Resultado {
	if cuentas == 0 {
		return nil
	}
	var rs []comprobar.Resultado
	clave, err := store.New(pool).ActiveSigningKey(ctx)
	switch {
	case err == nil, errors.Is(err, pgx.ErrNoRows):
		rs = append(rs, comprobar.ClaveFirma(clave.CreatedAt.Time, time.Now(), tokens.KeyMaxAge))
	default:
		rs = append(rs, comprobar.Resultado{Estado: comprobar.Aviso, Nombre: "Clave de firma", Detalle: "no se pudo mirar: " + err.Error()})
	}
	var descartados int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE state = 'discarded' AND queue <> $1 AND finalized_at > $2`,
		jobs.QueueWebhooks, time.Now().Add(-24*time.Hour)).Scan(&descartados); err != nil {
		return append(rs, comprobar.Resultado{Estado: comprobar.Aviso, Nombre: "Trabajos de fondo", Detalle: "no se pudo mirar: " + err.Error()})
	}
	return append(rs, comprobar.Descartados(descartados))
}
