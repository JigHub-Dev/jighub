package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/comprobar"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/novedad"
	"jighub/internal/rls"
	"jighub/internal/store"
)

const usoComprobar = "uso: jighub admin comprobar [--correo destino@ejemplo.com]"

// plazoComprobar acota cada comprobación que sale a la red.
const plazoComprobar = 15 * time.Second

// adminComprobar revisa la instalación y sale con error si algo está mal. A diferencia de las demás órdenes de «admin», no
// se detiene en el primer fallo: un ajuste o una base rotos son justo lo que tiene que contar.
func adminComprobar(args []string, w io.Writer) error {
	f := flag.NewFlagSet("comprobar", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	destino := f.String("correo", "", "manda un correo de prueba a esta dirección")
	if err := f.Parse(args); err != nil || f.NArg() > 0 {
		return errors.New(usoComprobar)
	}
	mal := comprobar.Informe(w, comprobaciones(context.Background(), *destino))
	if mal > 0 {
		return fmt.Errorf("comprobaciones que fallan: %d", mal)
	}
	return nil
}

func comprobaciones(ctx context.Context, destino string) []comprobar.Resultado {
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
	rs = append(rs, comprobarBase(ctx, cfg)...)
	if cfg.OSV { // el disco de PostgreSQL no se ve desde aquí: se dice lo que hace falta
		rs = append(rs, comprobar.Resultado{Estado: comprobar.Bien, Nombre: "Base de fallos (OSV)",
			Detalle: fmt.Sprintf("en el disco de PostgreSQL deben quedar 2 GiB libres; sus tablas paran en %d MB (JIGHUB_OSV_DB_MAX_MB)", cfg.OSVDBMaxMB)})
	}

	red, cancel := context.WithTimeout(ctx, plazoComprobar)
	defer cancel()
	if cfg.JigdURL != "" {
		rs = append(rs, comprobar.JigdRed(red, cfg.JigdURL, cfg.JigdCAFile))
	} else {
		rs = append(rs, comprobar.Jigd(cfg.JigdSocket, jigd.New(cfg.JigdSocket).Call(red, "ping", nil, nil)))
	}
	rs = append(rs, comprobar.Correo(correo, destino)...)
	if !comprobar.EsLocal(cfg.BaseURL) {
		web, cancel := context.WithTimeout(ctx, plazoComprobar)
		defer cancel()
		rs = append(rs, comprobar.Direccion(web, http.DefaultClient, cfg.BaseURL))
	}
	return rs
}

// comprobarBase conecta, mira versión, migraciones, aislamiento (en la nube) y si hay cuentas. No migra.
func comprobarBase(ctx context.Context, cfg config.Config) []comprobar.Resultado {
	ctx, cancel := context.WithTimeout(rls.Maintenance(ctx, "comprobación de la instalación"), plazoComprobar)
	defer cancel()
	mal := func(nombre string, err error, remedio string) comprobar.Resultado {
		return comprobar.Resultado{Estado: comprobar.Mal, Nombre: nombre, Detalle: db.Explain(err).Error(), Remedio: remedio}
	}
	const sinBase = "mira que PostgreSQL esté en marcha y que JIGHUB_DATABASE_URL sea correcta"
	pool, err := connectDB(ctx, cfg)
	if err != nil {
		return []comprobar.Resultado{mal("Base de datos", err, sinBase)}
	}
	defer pool.Close()
	var version int
	if err := pool.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil {
		return []comprobar.Resultado{mal("Base de datos", err, sinBase)}
	}
	rs := []comprobar.Resultado{comprobar.Postgres(version)}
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
	}
	if cfg.SitesDomain == "" && len(p.Goose)+len(p.River) == 0 {
		var encendidos int64
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM project_sites WHERE enabled").Scan(&encendidos); err != nil {
			return append(rs, mal("Sitios", err, "aplica las migraciones pendientes"))
		}
		rs = append(rs, comprobar.Sitios(cfg.SitesDomain, encendidos)...)
	}
	cuentas, err := store.New(pool).CountUsers(ctx)
	if err != nil {
		return append(rs, mal("Cuentas", err, "aplica las migraciones pendientes"))
	}
	if cfg.UpdateCheckURL != "" {
		rs = append(rs, comprobarVersion(ctx, pool))
	}
	return append(rs, comprobar.Dueno(cuentas))
}

// comprobarVersion dice lo último que se supo de la versión publicada; no pregunta nada fuera.
func comprobarVersion(ctx context.Context, pool *pgxpool.Pool) comprobar.Resultado {
	r := comprobar.Resultado{Estado: comprobar.Bien, Nombre: "Versión publicada", Detalle: "sin respuesta todavía"}
	s, err := novedad.Read(ctx, pool)
	switch {
	case err != nil:
		r.Estado, r.Detalle, r.Remedio = comprobar.Aviso, "no se pudo leer: "+err.Error(), "aplica las migraciones pendientes"
	case novedad.Newer(version, s.Version):
		r.Estado, r.Detalle, r.Remedio = comprobar.Aviso, "hay una versión nueva: "+s.Version+" (corre "+version+")", "notas: "+s.Notes
	case s.Version != "":
		r.Detalle = s.Version + " (corre " + version + ")"
	}
	return r
}
