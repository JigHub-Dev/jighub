package web

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/obs"
	"jighub/internal/rls"
)

// statsTTL es cuánto se reutiliza el resultado de las consultas de /metrics: Prometheus puede raspar a menudo y no queremos
// que cada raspado golpee la base.
const statsTTL = 15 * time.Second

// riverStates son los estados de river_job que se exponen (sin `completed`, que es la mayoría y se purga solo).
var riverStates = []string{"available", "pending", "running", "retryable", "scheduled", "cancelled", "discarded"}

// dbMetrics calcula, con pocas consultas baratas y guardadas unos segundos, las métricas que viven en la base:
// la cola River y las sesiones. También lee el estado del último respaldo si JIGHUB_BACKUP_STATUS_DIR apunta a un volumen
// compartido con el contenedor de respaldos.
type dbMetrics struct {
	pool      *pgxpool.Pool
	backupDir string

	mu   sync.Mutex
	At   time.Time `json:"-"`
	text []byte
}

func newDBMetrics(pool *pgxpool.Pool) *dbMetrics {
	return &dbMetrics{pool: pool, backupDir: strings.TrimSpace(os.Getenv("JIGHUB_BACKUP_STATUS_DIR"))}
}

// WriteMetrics escribe las métricas (del caché si es reciente).
func (m *dbMetrics) WriteMetrics(w io.Writer) {
	m.mu.Lock()
	if time.Since(m.At) > statsTTL || m.text == nil {
		m.text = m.collect()
		m.At = time.Now()
	}
	text := m.text
	m.mu.Unlock()
	_, _ = w.Write(text)
	m.writeBackup(w) // un archivo pequeño: se lee en cada raspado
}

func (m *dbMetrics) collect() []byte {
	ctx, cancel := context.WithTimeout(rls.Maintenance(context.Background(), "métricas de toda la instalación"), 3*time.Second) // idioma: no
	defer cancel()
	var b bytes.Buffer
	up := 1.0
	if err := m.collectRiver(ctx, &b); err != nil {
		up = 0
	}
	if err := m.collectSessions(ctx, &b); err != nil {
		up = 0
	}
	if err := m.collectSignups(ctx, &b); err != nil {
		up = 0
	}
	obs.GaugeSet{Name: "jighub_db_stats_ok", Help: "1 si las consultas de métricas a PostgreSQL funcionaron en el último cálculo.", Samples: []obs.Sample{{Value: up}}}.WriteMetrics(&b) // idioma: no
	return b.Bytes()
}

func (m *dbMetrics) collectRiver(ctx context.Context, w io.Writer) error {
	counts := map[[2]string]float64{}
	queues := map[string]bool{"default": true}
	rows, err := m.pool.Query(ctx, `SELECT queue, state::text, count(*) FROM river_job WHERE state <> 'completed' GROUP BY 1, 2`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var q, st string
		var n int64
		if err := rows.Scan(&q, &st, &n); err != nil {
			rows.Close()
			return err
		}
		counts[[2]string{q, st}] = float64(n)
		queues[q] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	failed := map[string]float64{}
	rows, err = m.pool.Query(ctx, `SELECT queue, count(*) FROM river_job WHERE state = 'discarded' AND finalized_at > now() - interval '1 hour' GROUP BY 1`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var q string
		var n int64
		if err := rows.Scan(&q, &n); err != nil {
			rows.Close()
			return err
		}
		failed[q] = float64(n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	oldest := map[string]float64{}
	rows, err = m.pool.Query(ctx, `SELECT queue, extract(epoch FROM now() - min(scheduled_at))::float8 FROM river_job WHERE state = 'available' GROUP BY 1`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var q string
		var age float64
		if err := rows.Scan(&q, &age); err != nil {
			rows.Close()
			return err
		}
		if age < 0 {
			age = 0
		}
		oldest[q] = age
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	names := make([]string, 0, len(queues))
	for q := range queues {
		names = append(names, q)
	}
	sort.Strings(names)
	var jobs, fails, ages []obs.Sample
	for _, q := range names {
		for _, st := range riverStates {
			jobs = append(jobs, obs.Sample{Labels: map[string]string{"queue": q, "state": st}, Value: counts[[2]string{q, st}]})
		}
		fails = append(fails, obs.Sample{Labels: map[string]string{"queue": q}, Value: failed[q]})
		ages = append(ages, obs.Sample{Labels: map[string]string{"queue": q}, Value: oldest[q]})
	}
	obs.GaugeSet{Name: "jighub_river_jobs", Help: "Trabajos de la cola River por cola y estado (sin los completados).", Samples: jobs}.WriteMetrics(w)                               // idioma: no
	obs.GaugeSet{Name: "jighub_river_jobs_discarded_last_hour", Help: "Trabajos descartados (agotaron sus reintentos) en la última hora, por cola.", Samples: fails}.WriteMetrics(w) // idioma: no
	obs.GaugeSet{Name: "jighub_river_oldest_available_age_seconds", Help: "Edad del trabajo disponible más antiguo (0 si no hay), por cola.", Samples: ages}.WriteMetrics(w)         // idioma: no
	return nil
}

// collectSignups: las altas y los reportes de 24 h, para alertar cuando llegan en masa.
func (m *dbMetrics) collectSignups(ctx context.Context, w io.Writer) error {
	var signups, reports int64
	err := m.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM users WHERE kind = 'person' AND created_at > now() - interval '24 hours'),
		(SELECT count(*) FROM reports WHERE created_at > now() - interval '24 hours')`).Scan(&signups, &reports)
	if err != nil {
		return err
	}
	obs.GaugeSet{Name: "jighub_signups_24h", Help: "Cuentas de persona creadas en las últimas 24 horas.", Samples: []obs.Sample{{Value: float64(signups)}}}.WriteMetrics(w) // idioma: no
	obs.GaugeSet{Name: "jighub_reports_24h", Help: "Reportes recibidos en las últimas 24 horas.", Samples: []obs.Sample{{Value: float64(reports)}}}.WriteMetrics(w)         // idioma: no
	return nil
}

func (m *dbMetrics) collectSessions(ctx context.Context, w io.Writer) error {
	var sessions, active, users int64
	err := m.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE last_seen_at > now() - interval '15 minutes'),
		count(DISTINCT user_id) FILTER (WHERE last_seen_at > now() - interval '15 minutes') FROM sessions WHERE expires_at > now() AND last_seen_at > now() - interval '14 days'`).Scan(&sessions, &active, &users)
	if err != nil {
		return err
	}
	obs.GaugeSet{Name: "jighub_sessions_valid", Help: "Sesiones web sin vencer.", Samples: []obs.Sample{{Value: float64(sessions)}}}.WriteMetrics(w)                                 // idioma: no
	obs.GaugeSet{Name: "jighub_sessions_active_15m", Help: "Sesiones web con actividad en los últimos 15 minutos.", Samples: []obs.Sample{{Value: float64(active)}}}.WriteMetrics(w) // idioma: no
	obs.GaugeSet{Name: "jighub_users_active_15m", Help: "Personas con actividad web en los últimos 15 minutos.", Samples: []obs.Sample{{Value: float64(users)}}}.WriteMetrics(w)     // idioma: no
	return nil
}

// respaldoViejo es lo que puede llevar el último respaldo bueno: son diarios, con dos horas de margen.
const respaldoViejo = 26 * time.Hour

// estadoRespaldo es «ok» o «atrasado» (también si nunca hubo uno) para /salud, que es pública: sin fechas ni rutas.
func estadoRespaldo(dir string, ahora time.Time) string {
	raw, err := os.ReadFile(filepath.Join(dir, "last_success"))
	if err != nil {
		return "atrasado"
	}
	v, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || ahora.Sub(time.Unix(v, 0)) > respaldoViejo {
		return "atrasado"
	}
	return "ok"
}

// vigilanciaParada es lo que puede llevar sin una pasada buena el vigilante del servidor, que pasa cada 5 minutos.
const vigilanciaParada = 30 * time.Minute

// estadoVigilancia es «ok» o «atrasada» según la marca que deja el vigilante (deploy/linux/ayudas.py) al terminar una pasada;
// si no pudo mandar un aviso la deja en 1970. Vacío sin marca: no hay vigilante (contenedores).
func estadoVigilancia(dir string, ahora time.Time) string {
	info, err := os.Stat(filepath.Join(dir, "latido"))
	switch {
	case err != nil:
		return ""
	case ahora.Sub(info.ModTime()) > vigilanciaParada:
		return "atrasada"
	}
	return "ok"
}

// writeBackup expone cuándo terminó bien el último respaldo y cuándo se intentó el último. El contenedor deploy/backup escribe
// last_success y last_attempt (segundos desde 1970) en un volumen que jighub monta de solo lectura. Si el directorio está
// configurado pero last_success falta, el valor es 0 (la edad sale enorme y la alerta salta: nunca hubo un respaldo).
func (m *dbMetrics) writeBackup(w io.Writer) {
	if m.backupDir == "" {
		return
	}
	read := func(name string) float64 {
		raw, err := os.ReadFile(filepath.Join(m.backupDir, name))
		if err != nil {
			return 0
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
		if err != nil || v < 0 {
			return 0
		}
		return v
	}
	obs.GaugeSet{Name: "jighub_backup_last_success_timestamp_seconds", Help: "Momento (epoch) en que terminó bien el último respaldo; 0 si no hay constancia.", Samples: []obs.Sample{{Value: read("last_success")}}}.WriteMetrics(w)      // idioma: no
	obs.GaugeSet{Name: "jighub_backup_last_attempt_timestamp_seconds", Help: "Momento (epoch) en que empezó el último intento de respaldo; 0 si no hay constancia.", Samples: []obs.Sample{{Value: read("last_attempt")}}}.WriteMetrics(w) // idioma: no
	// Sin archivo de verificación (está apagada por omisión) no salen: un 0 haría saltar alertas donde nadie la pidió.
	if at, good, _ := lastVerification(m.backupDir); !at.IsZero() {
		var result float64
		if good {
			result = 1
		}
		obs.GaugeSet{Name: "jighub_backup_last_verification_timestamp_seconds", Help: "Momento (epoch) de la última verificación del respaldo.", Samples: []obs.Sample{{Value: float64(at.Unix())}}}.WriteMetrics(w)           // idioma: no
		obs.GaugeSet{Name: "jighub_backup_last_verification_success", Help: "1 si la última verificación del respaldo salió bien; 0 si no o si no se pudo verificar.", Samples: []obs.Sample{{Value: result}}}.WriteMetrics(w) // idioma: no
	}
}
