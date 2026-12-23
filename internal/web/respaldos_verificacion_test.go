package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVerificacionDelRespaldo(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JIGHUB_BACKUP_STATUS_DIR", dir)
	metricas := func() string {
		var b strings.Builder
		(&dbMetrics{backupDir: dir}).writeBackup(&b)
		return b.String()
	}
	anota := func(linea string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "verificacion"), []byte(linea+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Sin archivo, o con uno que no se entiende, no se dice nada.
	for _, linea := range []string{"", "ayer SI bien", "1766000000 QUIZA x"} {
		if linea != "" {
			anota(linea)
		}
		s := backupTools().State(time.Now())
		if s.VerifiedAt != nil || s.VerificationOK != nil || s.VerificationError != "" || s.RestoreFailed {
			t.Errorf("%q: %+v", linea, s)
		}
		if out := metricas(); strings.Contains(out, "verification") {
			t.Errorf("%q: métricas de una verificación que no consta: %s", linea, out)
		}
	}

	anota("1766000000 SI jighub-x: se restaura (1 cuentas, 1 proyectos, 0 archivos referenciados)")
	s := backupTools().State(time.Now())
	if s.VerifiedAt == nil || s.VerifiedAt.Unix() != 1766000000 || s.VerificationOK == nil || !*s.VerificationOK || s.VerificationError != "" {
		t.Errorf("SI: %+v", s)
	}
	if out := metricas(); !strings.Contains(out, "jighub_backup_last_verification_timestamp_seconds 1.766e+09\n") ||
		!strings.Contains(out, "jighub_backup_last_verification_success 1\n") {
		t.Errorf("métricas con SI: %s", out)
	}

	anota("1766000000 NO jighub-x: faltan o no miden lo anotado 1 de 2 archivos referenciados (el primero, acme/secreto.pdf)")
	s = backupTools().State(time.Now())
	if s.VerificationOK == nil || *s.VerificationOK || s.VerificationError != "jighub-x: faltan o no miden lo anotado 1 de 2 archivos referenciados" {
		t.Errorf("NO: %+v", s)
	}
	if out := metricas(); !strings.Contains(out, "jighub_backup_last_verification_success 0\n") {
		t.Errorf("métricas con NO: %s", out)
	}

	anota("1766000000 NO sin verificar: no hay ningún respaldo en /srv/copias y postgres://u:clave@db.interna/jighub")
	s = backupTools().State(time.Now())
	for _, no := range []string{"/srv", "copias", "db.interna", "clave@"} {
		if strings.Contains(s.VerificationError, no) {
			t.Errorf("el motivo enseña %q: %s", no, s.VerificationError)
		}
	}
	if !strings.HasPrefix(s.VerificationError, "sin verificar: no hay ningún respaldo en …") {
		t.Errorf("motivo: %s", s.VerificationError)
	}
}
