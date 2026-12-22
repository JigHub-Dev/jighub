package web

// «Respaldos» en la administración. jighub no respalda: lee lo que deja el proceso de respaldo (deploy/backup/backup.sh) en
// JIGHUB_BACKUP_STATUS_DIR y, para pedir uno, escribe JIGHUB_BACKUP_REQUEST_FILE, que ese proceso recoge. Del pedido solo
// cuenta la fecha del archivo.

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/quota"
	"jighub/internal/store"
)

func init() {
	auditLabels[audit.BackupRequested] = "Pidió un respaldo"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /admin/respaldos", s.adminOnly(s.adminBackups))
		g.HandleFunc("POST /admin/respaldos", s.adminOnly(s.adminAskBackup))
	})
}

// respaldoEnMarcha es cuánto se da por vivo un intento que no dijo cómo acabó; después se puede volver a pedir.
const respaldoEnMarcha = 6 * time.Hour

// AdminBackupsVM es la página.
type AdminBackupsVM struct {
	Page
	Known     bool      // hay carpeta de estado
	Last      time.Time // cero: no consta ningún respaldo completo
	Size      string    // vacío: sin dato
	Checked   bool
	RestoreOK time.Time // última restauración de prueba buena (solo el servidor con systemd)
	// Lo que además mira el correo a la administración (internal/jobs/alertas.go).
	Late, Failed, RestoreFailed bool
	Notes                       []string // lo que va mal o está a medias
	CanAsk                      bool
	NoAsk                       bool // este despliegue no recoge pedidos
}

func backupDirs() (status, request string) {
	return strings.TrimSpace(os.Getenv("JIGHUB_BACKUP_STATUS_DIR")), strings.TrimSpace(os.Getenv("JIGHUB_BACKUP_REQUEST_FILE"))
}

// ReadBackups es la lectura de /admin/respaldos para quien no sirve la página.
func ReadBackups(now time.Time) AdminBackupsVM {
	status, request := backupDirs()
	return readBackups(status, request, now)
}

// readBackups junta lo que dicen la carpeta de estado y el pedido. Lo que falta se queda sin decir.
func readBackups(dir, request string, now time.Time) (vm AdminBackupsVM) {
	if dir == "" {
		return vm
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return vm
	}
	vm.Known = true
	text := func(name string) string {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(raw))
	}
	epoch := func(s string) time.Time {
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil || v <= 0 {
			return time.Time{}
		}
		return time.Unix(v, 0)
	}
	modTime := func(name string) time.Time {
		info, err := os.Stat(name)
		if err != nil {
			return time.Time{}
		}
		return info.ModTime()
	}

	success := text("last_success")
	vm.Last = epoch(success)
	vm.Late = !vm.Last.IsZero() && now.Sub(vm.Last) > respaldoViejo
	if f := strings.Fields(text("last_success_info")); len(f) == 3 && f[0] == success {
		if n, err := strconv.ParseInt(f[1], 10, 64); err == nil && n > 0 {
			vm.Size = quota.Size(n)
		}
		vm.Checked = f[2] == "comprobado"
	}
	attempt, failure := epoch(text("last_attempt")), epoch(text("last_failure"))
	running := false
	switch {
	case attempt.IsZero() || !attempt.After(vm.Last):
	case !failure.Before(attempt):
		vm.Failed = true
		vm.Notes = append(vm.Notes, "El último intento, el "+fechaHora(attempt)+", no terminó bien. El motivo está en el registro del respaldo.")
	default:
		running = now.Sub(attempt) < respaldoEnMarcha
		vm.Notes = append(vm.Notes, "Hay un respaldo empezado el "+fechaHora(attempt)+" que no ha terminado.")
	}
	if request != "" {
		if asked := modTime(request); !asked.IsZero() && asked.Truncate(time.Second).After(attempt) && asked.Truncate(time.Second).After(vm.Last) {
			vm.Notes = append(vm.Notes, "Pedido el "+fechaHora(asked)+"; todavía no ha empezado.")
		}
	}
	if !modTime(filepath.Join(dir, "copia_externa_fallo")).IsZero() {
		vm.Notes = append(vm.Notes, "La última copia fuera de esta máquina falló: esa copia solo está aquí.")
	}
	if a := text("aviso_sitio"); a != "" {
		vm.Notes = append(vm.Notes, capitalize(a)+".")
	}
	if !modTime(filepath.Join(dir, "restauracion_fallo")).IsZero() {
		vm.RestoreFailed = true
		vm.Notes = append(vm.Notes, "La última restauración de prueba falló.")
	}
	vm.RestoreOK = modTime(filepath.Join(dir, "restauracion_ok"))
	vm.NoAsk = request == ""
	vm.CanAsk = request != "" && !running
	return vm
}

// askBackup deja el pedido entero y de una vez (systemd lo ve al renombrarlo).
func askBackup(path string) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no hace nada si ya se renombró
	_, err = f.WriteString(strconv.FormatInt(time.Now().Unix(), 10) + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o644)
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s *Server) adminBackups(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	status, request := backupDirs()
	vm := readBackups(status, request, time.Now())
	vm.Page = s.adminPage(w, r, u, "Respaldos", "Respaldos")
	s.render(w, r, http.StatusOK, adminBackupsPage(vm))
}

func (s *Server) adminAskBackup(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	status, request := backupDirs()
	if status == "" || request == "" {
		s.notFound(w, r)
		return
	}
	err := s.accounts.AdminRequestBackup(r.Context(), c, func() error { return askBackup(request) })
	if err != nil && accounts.KindOf(err) != accounts.KindForbidden {
		slog.ErrorContext(r.Context(), "administración: no se pudo pedir el respaldo", "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos pedir el respaldo", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	s.finish(w, r, "/admin/respaldos", err, "Respaldo pedido. Empieza en un minuto como mucho.")
}
