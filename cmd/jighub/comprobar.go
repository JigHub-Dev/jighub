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
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/notify"
	"jighub/internal/novedad"
	"jighub/internal/rls"
	"jighub/internal/rotarsecreto"
	"jighub/internal/salud"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/textos"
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
	rs := comprobaciones(enTerminal(), nil, *destino)
	if *webhook {
		rs = append(rs, comprobarWebhook(enTerminal()))
	}
	mal := comprobar.Informe(w, rs)
	if mal > 0 {
		return fmt.Errorf("comprobaciones que fallan: %d", mal)
	}
	return nil
}

// enTerminal es el contexto de las órdenes de la terminal, que escriben en español.
func enTerminal() context.Context { return idioma.Con(context.Background(), string(idioma.ES)) }

// comprobaciones mira la instalación. Con pool nil abre (y cierra) su propia conexión; el servidor le pasa la suya.
func comprobaciones(ctx context.Context, pool *pgxpool.Pool, destino string) []comprobar.Resultado {
	cfg, err := config.FromEnv()
	sobran := comprobar.Desconocidas(os.Environ())
	if err != nil {
		return append(sobran, comprobar.Linea(comprobar.Mal, textos.ComunAjustes.T, comprobar.Fallo(err), textos.DiagAjustesInvalidos.T))
	}
	correo := notify.MailFromEnv(cfg.BaseURL)
	rs := append(comprobar.Ajustes(cfg, correo), sobran...)
	rs = append(rs, comprobar.Claves(cfg.SecretKey, cfg.DataDir))
	if os.Geteuid() == 0 {
		rs = append(rs, comprobar.Linea(comprobar.Aviso, textos.DiagNomPermisos.T, textos.DiagComoRoot.T, textos.DiagComoRootRemedio.T))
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
		rs = append(rs, comprobar.Linea(comprobar.Bien, textos.DiagNomOSV.T,
			func(c context.Context) string { return textos.DiagOSV.T(c, cfg.OSVDBMaxMB) }, nil))
	}

	red, cancel := context.WithTimeout(ctx, plazoComprobar)
	defer cancel()
	if err := cfg.ExigeJigd(); err != nil {
		rs = append(rs, comprobar.Jigd(textos.DiagSinDireccion.En(idioma.ES), err))
	} else if cfg.JigdURL != "" {
		rs = append(rs, comprobar.JigdRed(red, cfg.JigdURL, cfg.JigdCAFile))
	} else {
		rs = append(rs, comprobar.Jigd(cfg.JigdSocket, jigd.New(cfg.JigdSocket).Call(red, "ping", nil, nil)))
	}
	rs = append(rs, comprobar.CorreoEn(ctx, correo, destino)...)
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
	linea := func(e comprobar.Estado, detalle, remedio comprobar.Frase) comprobar.Resultado {
		return comprobar.Linea(e, textos.DiagNomWebhook.T, detalle, remedio)
	}
	cfg, err := config.FromEnv()
	switch {
	case err != nil:
		return linea(comprobar.Mal, comprobar.Fallo(err), nil)
	case cfg.AlertWebhookURL == "":
		return linea(comprobar.Mal, textos.DiagWebhookSinDir.T, textos.DiagWebhookDefine.T)
	}
	ctx, cancel := context.WithTimeout(ctx, plazoComprobar)
	defer cancel()
	if err := salud.Webhook(cfg.AlertWebhookURL)(ctx, "prueba", "jighub: aviso de prueba", "Si lees esto, los avisos de la instalación llegan aquí."); err != nil {
		return linea(comprobar.Mal, comprobar.Fallo(err), textos.DiagWebhookRevisa.T)
	}
	return linea(comprobar.Bien, textos.DiagWebhookEntregado.T, nil)
}

// comprobarBase conecta, mira versión, migraciones, aislamiento (en la nube) y si hay cuentas. No migra.
func comprobarBase(ctx context.Context, cfg config.Config, pool *pgxpool.Pool) []comprobar.Resultado {
	ctx, cancel := context.WithTimeout(rls.Maintenance(ctx, "comprobación de la instalación"), plazoComprobar)
	defer cancel()
	mal := func(nombre idioma.Texto, err error, remedio idioma.Texto) comprobar.Resultado {
		return comprobar.Linea(comprobar.Mal, nombre.T, comprobar.Fallo(db.Explain(err)), remedio.T)
	}
	sinBase := textos.DiagSinBase
	if pool == nil {
		propio, err := connectDB(ctx, cfg)
		if err != nil {
			return []comprobar.Resultado{mal(textos.DiagNomBase, err, sinBase)}
		}
		defer propio.Close()
		pool = propio
	}
	var servidor int
	if err := pool.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&servidor); err != nil {
		return []comprobar.Resultado{mal(textos.DiagNomBase, err, sinBase)}
	}
	rs := []comprobar.Resultado{comprobar.Postgres(servidor)}
	p, err := db.MigracionesPendientes(ctx, pool)
	if err != nil {
		return append(rs, mal(textos.DiagNomMigraciones, err, textos.DiagEsquemaRemedio))
	}
	rs = append(rs, comprobar.Migraciones(p))
	if p.BaseVacia {
		return rs
	}
	if cfg.Mode == config.ModeCloud && len(p.Goose)+len(p.River) == 0 {
		if err := db.VerifyCloud(ctx, pool); err != nil {
			return append(rs, mal(textos.DiagNomAislamiento, err, textos.DiagNubeRemedio))
		}
		if r, hay := comprobarDescuadres(ctx, pool); hay {
			rs = append(rs, r)
		}
	}
	if cfg.SitesDomain == "" && len(p.Goose)+len(p.River) == 0 {
		var encendidos int64
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM project_sites WHERE enabled").Scan(&encendidos); err != nil {
			return append(rs, mal(textos.DiagNomSitios, err, textos.DiagAplicaMigraciones))
		}
		rs = append(rs, comprobar.Sitios(cfg.SitesDomain, encendidos)...)
	}
	if err := auth.CheckWayIn(ctx, store.New(pool), cfg.BaseURL, cfg.GitHub.Enabled(), cfg.Google.Enabled(), cfg.Mode == config.ModeCloud); errors.Is(err, auth.ErrSinFormaDeEntrar) {
		rs = append(rs, comprobar.Linea(comprobar.Mal, textos.DiagNomFormaDeEntrar.T, textos.DiagSinFormaDeEntrar.T, textos.DiagFormaRemedio.T))
	} else if err != nil {
		rs = append(rs, mal(textos.DiagNomFormaDeEntrar, err, textos.DiagAplicaMigraciones))
	}
	cuentas, err := store.New(pool).CountUsers(ctx)
	if err != nil {
		return append(rs, mal(textos.DiagNomCuentas, err, textos.DiagAplicaMigraciones))
	}
	if cfg.UpdateCheckURL != "" {
		rs = append(rs, comprobarVersion(ctx, pool))
	}
	rs = append(rs, comprobarFuncionamiento(ctx, cfg, pool, cuentas)...)
	return append(rs, comprobar.Dueno(cuentas))
}

// comprobarDescuadres avisa de las filas que quedaron con una organización distinta de la de su fila padre o su proyecto.
func comprobarDescuadres(ctx context.Context, pool *pgxpool.Pool) (comprobar.Resultado, bool) {
	linea := func(detalle comprobar.Frase) comprobar.Resultado {
		return comprobar.Linea(comprobar.Aviso, textos.DiagNomFilas.T, detalle, textos.DiagFilasRemedio.T)
	}
	d, err := db.Descuadres(ctx, pool)
	if err != nil {
		return linea(func(c context.Context) string { return textos.DiagNoSeComprobo.T(c, idioma.Mensaje(c, err)) }), true
	}
	var tablas []string
	for _, t := range d {
		tablas = append(tablas, fmt.Sprintf("%s (%d)", t.Tabla, t.Filas))
	}
	lista := strings.Join(tablas, ", ")
	return linea(func(c context.Context) string { return textos.DiagFilasNoCoinciden.T(c, lista) }), len(tablas) > 0
}

// comprobarVersion dice lo último que se supo de la versión publicada; no pregunta nada fuera.
func comprobarVersion(ctx context.Context, pool *pgxpool.Pool) comprobar.Resultado {
	s, err := novedad.Read(ctx, pool)
	if err != nil {
		return comprobar.Linea(comprobar.Aviso, textos.DiagNomVersion.T,
			func(c context.Context) string {
				return textos.DiagVersionNoSeLeyo.T(c, version, idioma.Mensaje(c, err))
			}, textos.DiagAplicaMigraciones.T)
	}
	return comprobar.Version(version, s.Version, s.Notes, novedad.Newer(version, s.Version))
}

// comprobarFuncionamiento mira la clave de firma y los trabajos descartados. En una instalación sin cuentas no hay nada que mirar.
func comprobarFuncionamiento(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, cuentas int64) []comprobar.Resultado {
	if cuentas == 0 {
		return nil
	}
	var rs []comprobar.Resultado
	if r, mal := comprobarLlaveAbre(ctx, cfg, pool); mal {
		rs = append(rs, r)
	}
	clave, err := store.New(pool).ActiveSigningKey(ctx)
	switch {
	case err == nil, errors.Is(err, pgx.ErrNoRows):
		rs = append(rs, comprobar.ClaveFirma(clave.CreatedAt.Time, time.Now(), tokens.KeyMaxAge))
	default:
		rs = append(rs, noSeMiro(textos.DiagNomClaveFirma, err))
	}
	var descartados int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE state = 'discarded' AND queue <> $1 AND finalized_at > $2`,
		jobs.QueueWebhooks, time.Now().Add(-24*time.Hour)).Scan(&descartados); err != nil {
		return append(rs, noSeMiro(textos.DiagNomTrabajos, err))
	}
	return append(rs, comprobar.Descartados(descartados))
}

// comprobarLlaveAbre avisa de una clave de cifrado que está bien escrita pero no es con la que se guardó: jighub arranca igual y
// solo falla lo que la usa. A medias de un cambio de clave hay valores de las dos y no se mira.
func comprobarLlaveAbre(ctx context.Context, cfg config.Config, pool *pgxpool.Pool) (comprobar.Resultado, bool) {
	var nada comprobar.Resultado
	if cfg.SecretKeyAnterior != "" {
		return nada, false
	}
	clave, err := secretbox.LoadExistingMasterKey(cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return nada, false // ya lo dice la línea de la clave
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return noSeMiro(textos.DiagNomClave, err), true
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := rotarsecreto.Comprobar(ctx, tx, clave); err != nil {
		return comprobar.Linea(comprobar.Mal, textos.DiagNomClave.T, comprobar.Fallo(err), textos.DiagClaveNoAbreRemedio.T), true
	}
	return nada, false
}

func noSeMiro(nombre idioma.Texto, err error) comprobar.Resultado {
	return comprobar.Linea(comprobar.Aviso, nombre.T, func(c context.Context) string { return textos.DiagNoSeMiro.T(c, idioma.Mensaje(c, err)) }, nil)
}
