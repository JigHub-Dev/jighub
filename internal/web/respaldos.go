package web

// «Respaldos» en la administración. jighub no respalda: lee lo que deja el proceso de respaldo (deploy/backup/backup.sh) en
// JIGHUB_BACKUP_STATUS_DIR y, para pedir uno, escribe JIGHUB_BACKUP_REQUEST_FILE, que ese proceso recoge. Del pedido solo
// cuenta la fecha del archivo.

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/claves"
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditText(audit.BackupRequested, textos.OrgHRespaldoPidio)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		s.api.SetBackups(backupTools()) // /api/v1/instance/backups
		g.HandleFunc("GET /admin/respaldos", s.adminOnly(s.adminBackups))
		g.HandleFunc("POST /admin/respaldos", s.adminOnly(s.adminAskBackup))
	})
}

// respaldoEnMarcha es cuánto se da por vivo un intento que no dijo cómo acabó; después se puede volver a pedir.
const respaldoEnMarcha = 6 * time.Hour

func backupDirs() (status, request string) {
	return strings.TrimSpace(os.Getenv("JIGHUB_BACKUP_STATUS_DIR")), strings.TrimSpace(os.Getenv("JIGHUB_BACKUP_REQUEST_FILE"))
}

// ReadBackups es la lectura de /admin/respaldos para quien no sirve la página.
func ReadBackups(now time.Time) vadmin.AdminBackupsVM {
	status, request := backupDirs()
	return readBackups(idioma.Con(context.Background(), string(idioma.ES)), status, request, now) // la API la lee en español
}

// readBackups junta lo que dicen la carpeta de estado y el pedido. Lo que falta se queda sin decir.
func readBackups(ctx context.Context, dir, request string, now time.Time) (vm vadmin.AdminBackupsVM) {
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
		vm.Checked = f[2] == "comprobado" // idioma: no, lo escribe el respaldo
	}
	attempt, failure := epoch(text("last_attempt")), epoch(text("last_failure"))
	running := false
	switch {
	case attempt.IsZero() || !attempt.After(vm.Last):
	case !failure.Before(attempt):
		vm.Failed = true
		vm.Notes = append(vm.Notes, textos.OrgHRespaldoFallo.T(ctx, idioma.DiaHora(ctx, attempt.Local())))
	default:
		running = now.Sub(attempt) < respaldoEnMarcha
		vm.Notes = append(vm.Notes, textos.OrgHRespaldoSinTerminar.T(ctx, idioma.DiaHora(ctx, attempt.Local())))
	}
	if request != "" {
		if asked := modTime(request); !asked.IsZero() && asked.Truncate(time.Second).After(attempt) && asked.Truncate(time.Second).After(vm.Last) {
			vm.Notes = append(vm.Notes, textos.OrgHRespaldoPedidoEl.T(ctx, idioma.DiaHora(ctx, asked.Local())))
		}
	}
	if !modTime(filepath.Join(dir, "copia_externa_fallo")).IsZero() {
		vm.OffsiteFailed = true
		vm.Notes = append(vm.Notes, textos.OrgHRespaldoCopiaFuera.T(ctx))
	}
	if a := text("aviso_sitio"); a != "" {
		vm.Room = a
		vm.Notes = append(vm.Notes, vbase.Capitalize(a)+".")
	}
	if !modTime(filepath.Join(dir, "restauracion_fallo")).IsZero() {
		vm.RestoreFailed = true
		vm.Notes = append(vm.Notes, textos.OrgHRespaldoRestauracion.T(ctx))
	}
	vm.RestoreOK = modTime(filepath.Join(dir, "restauracion_ok"))
	vm.VerifiedAt, vm.VerifiedOK, vm.VerifyReason = lastVerification(dir)
	vm.NoAsk = request == ""
	vm.CanAsk = request != "" && !running
	return vm
}

// lastVerification lee lo que dejó verificar.sh en «verificacion»: «<segundos desde 1970> SI|NO <motivo>». Sin archivo o con
// otra cosa dentro, at es cero. El motivo solo se da con NO.
func lastVerification(dir string) (at time.Time, good bool, reason string) {
	raw, err := os.ReadFile(filepath.Join(dir, "verificacion"))
	if err != nil {
		return at, false, ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")
	stamp, rest, _ := strings.Cut(line, " ")
	result, why, _ := strings.Cut(rest, " ")
	v, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || v <= 0 || result != "SI" && result != "NO" {
		return at, false, ""
	}
	if result == "NO" {
		reason = safeReason(why)
	}
	return time.Unix(v, 0), result == "SI", reason
}

var (
	firstMissingFile = regexp.MustCompile(`\s*\(el primero,.*$`) // la clave de almacenamiento de un archivo
	anyPath          = regexp.MustCompile(`[^\s«»()'"]*[/\\][^\s«»()'":;,]*`)
)

// safeReason quita del motivo las claves, las rutas y direcciones y el nombre del archivo que falta: el detalle entero está en el
// registro del respaldo.
func safeReason(s string) string {
	s = claves.Redact(strings.ToValidUTF8(s, ""))
	s = anyPath.ReplaceAllString(firstMissingFile.ReplaceAllString(s, ""), "…")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return strings.TrimSpace(s)
}

// backupTools es lo mismo que la página, para la API.
func backupTools() api.BackupTools {
	t := api.BackupTools{State: func(now time.Time) api.BackupState {
		vm := ReadBackups(now)
		out := api.BackupState{Known: vm.Known, Size: vm.Size, Verified: vm.Checked, Late: vm.Late, Failed: vm.Failed, OffsiteFailed: vm.OffsiteFailed,
			RestoreFailed: vm.RestoreFailed, Notes: []string{}, CanRequest: vm.CanAsk}
		out.Notes = append(out.Notes, vm.Notes...)
		if !vm.Last.IsZero() {
			at := vm.Last.UTC()
			out.LastSuccess = &at
		}
		if !vm.RestoreOK.IsZero() {
			at := vm.RestoreOK.UTC()
			out.RestoreOK = &at
		}
		if !vm.VerifiedAt.IsZero() {
			at, good := vm.VerifiedAt.UTC(), vm.VerifiedOK
			out.VerifiedAt, out.VerificationOK, out.VerificationError = &at, &good, vm.VerifyReason
		}
		return out
	}}
	if _, request := backupDirs(); request != "" {
		t.Request = func() error { return askBackup(request) }
	}
	return t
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
	ctx := r.Context()
	vm := readBackups(ctx, status, request, time.Now())
	vm.Page = s.adminPage(w, r, u, textos.OrgATabBackups.T(ctx), textos.OrgATabBackups.T(ctx))
	s.render(w, r, http.StatusOK, vadmin.AdminBackupsPage(vm))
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
	// El formulario puede ser de antes: se mira otra vez, como en la API.
	if vm := readBackups(r.Context(), status, request, time.Now()); !vm.Known {
		s.notFound(w, r)
		return
	} else if !vm.CanAsk {
		s.finish(w, r, "/admin/respaldos", errString(textos.OrgHRespaldoEnMarcha.T(r.Context())), "")
		return
	}
	err := s.accounts.AdminRequestBackup(r.Context(), c, func() error { return askBackup(request) })
	if err != nil && accounts.KindOf(err) != accounts.KindForbidden {
		slog.ErrorContext(r.Context(), "administración: no se pudo pedir el respaldo", "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.OrgHRespaldoNoPedido.T(r.Context()), textos.OrgAOurFault.T(r.Context()))
		return
	}
	s.finish(w, r, "/admin/respaldos", err, textos.OrgHRespaldoPedido.T(r.Context()))
}
