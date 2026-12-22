package main

import (
	"os"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/config"
	"jighub/internal/jobs"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web"
)

// adminAlerts arma los correos a la administración cuando algo falla. Sin correo no hay ninguno, y con JIGHUB_ALERT_EMAIL
// tampoco: ahí avisa el vigilante del servidor (deploy/linux/ayudas.py), también cuando jighub está caído.
func adminAlerts(cfg config.Config, pool *pgxpool.Pool, q store.Querier, mailer *notify.Mailer, srv *web.Server) jobs.Option {
	// Con tope de instalación del disco avisa internal/espacio, una vez y aunque no haya correo («Para mirar»).
	if srv.Space().Total > 0 && os.Getenv("JIGHUB_ALERT_EMAIL") == "" {
		srv.Space().DiskUsed = func() (int, error) { return diskUsed(cfg.DataDir) }
	}
	if !mailer.Cfg.Enabled() || os.Getenv("JIGHUB_ALERT_EMAIL") != "" {
		return jobs.WithAdminAlerts(nil)
	}
	a := &jobs.AdminAlerts{Pool: pool, Q: q, Mail: mailer, BaseURL: cfg.BaseURL, Backups: func(now time.Time) jobs.BackupState {
		vm := web.ReadBackups(now)
		return jobs.BackupState{Known: vm.Known, Last: vm.Last, Late: vm.Late, Failed: vm.Failed, RestoreFailed: vm.RestoreFailed}
	}}
	if srv.Space().Total <= 0 { // con tope de instalación ya avisa internal/espacio (arriba)
		a.DiskUsed = func() (int, error) { return diskUsed(cfg.DataDir) }
	}
	return jobs.WithAdminAlerts(a)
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
