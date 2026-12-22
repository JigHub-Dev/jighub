package web_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMetricsExposeQueueSessionsBackupAndJigd(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "last_success"), []byte("1766000000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JIGHUB_BACKUP_STATUS_DIR", dir)
	e := newEnv(t)
	e.login(t)
	if _, err := e.pool(t).Exec(t.Context(), `INSERT INTO river_job (state, queue, kind, args, max_attempts, finalized_at, errors)
		VALUES ('discarded', 'default', 'x', '{}', 1, now(), '{}'), ('available', 'default', 'x', '{}', 1, NULL, '{}')`); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/metrics", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Request-Id", "prueba-metricas-1")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	out := body(w)
	if w.Code != 200 {
		t.Fatalf("/metrics: %d %s", w.Code, out)
	}
	if got := w.Header().Get("X-Request-Id"); got != "prueba-metricas-1" {
		t.Errorf("la respuesta debe devolver el X-Request-Id entrante, devolvió %q", got)
	}
	for _, want := range []string{
		`jighub_river_jobs{queue="default",state="discarded"} 1`,
		`jighub_river_jobs{queue="default",state="available"} 1`,
		`jighub_river_jobs{queue="default",state="running"} 0`,
		`jighub_river_jobs_discarded_last_hour{queue="default"} 1`,
		`jighub_river_oldest_available_age_seconds{queue="default"}`,
		`jighub_db_stats_ok 1`,
		`jighub_sessions_valid`,
		`jighub_users_active_15m`,
		`jighub_backup_last_success_timestamp_seconds 1.766e+09`,
		`jighub_backup_last_attempt_timestamp_seconds 0`,
		`jighub_jigd_call_duration_seconds_count{op="ping"}`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q", want)
		}
	}
}

func TestEveryResponseCarriesRequestID(t *testing.T) {
	e := newEnv(t)
	w := e.get(t, "/salud")
	id := w.Header().Get("X-Request-Id")
	if len(id) != 32 {
		t.Fatalf("debía generar un id de 32 caracteres: %q", id)
	}
	if id2 := e.get(t, "/salud").Header().Get("X-Request-Id"); id2 == id {
		t.Error("cada petición debe tener su propio id")
	}
}
