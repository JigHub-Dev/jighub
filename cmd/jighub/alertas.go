package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/deps/osv"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/salud"
	"jighub/internal/store"
	"jighub/internal/web"
)

// newHealth arma la vigilancia de la instalación. El correo no sale sin SMTP ni con JIGHUB_ALERT_EMAIL (ahí avisa el
// vigilante del servidor, deploy/linux/ayudas.py, también cuando jighub está caído); el webhook, si está puesto, siempre.
func newHealth(cfg config.Config, pool *pgxpool.Pool, q store.Querier, jd *jigd.Client, mailer *notify.Mailer, srv *web.Server, queueUp func() bool) *salud.Vigia {
	watched := os.Getenv("JIGHUB_ALERT_EMAIL") != ""
	disk := func() (int, error) { return diskUsed(cfg.DataDir) }
	v := &salud.Vigia{Pool: pool, Q: q, BaseURL: cfg.BaseURL, ColaViva: queueUp, Disco: disk, Memoria: salud.MemoriaLibre,
		BaseSinSitio: db.DiskFullAt,
		Certificado:  salud.CertificadoDe(cfg.BaseURL), Vigilante: watched,
		Jigd: func(ctx context.Context) error { return jd.Call(ctx, "ping", nil, nil) }, Danado: jd.DamagedAt,
		Respaldos: func(now time.Time) salud.Respaldo {
			vm := web.ReadBackups(now)
			return salud.Respaldo{Known: vm.Known, Last: vm.Last, Late: vm.Late, Failed: vm.Failed, RestoreFailed: vm.RestoreFailed,
				OffsiteFailed: vm.OffsiteFailed, Room: vm.Room}
		}}
	if cfg.OSV {
		v.OSVFallos = osv.New(q).Failures
	}
	// El instalador deja ese archivo junto a la marca de disco lleno cuando jigd.toml se quedó sin ella.
	if cfg.DiskFullFile != "" {
		marca := filepath.Join(filepath.Dir(cfg.DiskFullFile), "jigd-sin-freno")
		v.JigSinFreno = func() bool { _, err := os.Stat(marca); return err == nil }
	}
	if cfg.CodeSearch != "postgres" {
		v.Buscador = jd.ServesCodeSearch
	}
	// Con tope de instalación el correo del disco lo manda internal/espacio, una vez y aunque no haya correo («Avisos»).
	if srv.Space().Total > 0 && !watched {
		srv.Space().DiskUsed = disk
		v.DiscoAjeno = true
		srv.Space().DiskPolicy = v.PoliticaDisco
	}
	// El de jigd, si los clientes le hablan por https, y el comodín de los sitios, que suele renovarse aparte.
	if fn := salud.CertificadoDe(cfg.JigdPublicURL); fn != nil && cfg.JigdPublicURL != cfg.BaseURL {
		v.Otros = append(v.Otros, salud.OtroCertificado{Clave: salud.CertificadoJigd, Nombre: "Certificado de jigd", Vence: fn})
	}
	if cfg.SitesDomain != "" && cfg.PublicTLS() {
		if fn := salud.CertificadoDe("https://certificado." + cfg.SitesDomain); fn != nil {
			v.Otros = append(v.Otros, salud.OtroCertificado{Clave: salud.CertificadoSitios, Nombre: "Certificado de los sitios", Vence: fn})
		}
	}
	if mailer.Cfg.Enabled() {
		v.CorreoFallos = mailer.Failing
		if !watched {
			v.Mail = mailer
		}
	}
	if cfg.AlertWebhookURL != "" {
		v.Webhook = salud.Webhook(cfg.AlertWebhookURL)
	}
	if cfg.HeartbeatURL != "" {
		v.Latido = salud.Latido(cfg.HeartbeatURL)
	}
	return v
}

// avisarBuscador deja en el registro que el motor no atiende la búsqueda que se le pide. Por red el motor comprueba los tokens
// con las claves que publica jighub: hasta que atiende, no se sabe.
func avisarBuscador(ctx context.Context, serves func(context.Context) (bool, error), every time.Duration) {
	for {
		probe, cancel := context.WithTimeout(ctx, 10*time.Second)
		ok, err := serves(probe)
		cancel()
		if err == nil {
			if !ok {
				slog.Warn("JIGHUB_CODE_SEARCH pide el buscador del motor y el motor no lo atiende: contesta PostgreSQL. Hace falta jighubd con JIGHUBD_CODE_SEARCH=true y JIGHUB_JIGD_URL; por JIGHUB_JIGD_SOCKET no se atiende") // idioma: no (registro)
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// diskUsed es el porcentaje ocupado del disco donde está path, como lo cuenta `df`.
func diskUsed(path string) (int, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return 0, err
	}
	used := uint64(s.Blocks) - uint64(s.Bfree)
	total := used + uint64(s.Bavail)
	if total == 0 {
		return 0, nil
	}
	return int(used * 100 / total), nil
}
