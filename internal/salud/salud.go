// Package salud dice cómo va la instalación y avisa a quien la administra cuando algo falla, sin necesidad de Prometheus.
// La misma lista de comprobaciones la enseñan /admin, la API, MCP y jh, y de ella salen el correo y el webhook.
package salud

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/index"
	"jighub/internal/jobs"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Estado de una comprobación.
type Estado string

const (
	Bien    Estado = "bien"
	Mal     Estado = "mal"
	SinDato Estado = "sin_dato" // desde aquí no se puede saber; nunca avisa
)

// Senal es una comprobación y lo que dice ahora. No lleva datos de personas ni de proyectos.
type Senal struct {
	Clave   string `json:"key"`
	Nombre  string `json:"name"`
	Estado  Estado `json:"state"`
	Detalle string `json:"detail"`
	Remedio string `json:"remedy,omitempty"`
	// Silenciada: hasta entonces no avisa (preferencias.go).
	Silenciada *time.Time `json:"muted_until,omitempty"`
}

// Claves de las comprobaciones. Cada una tiene su fila «alerta:<clave>» en instance_settings: el valor dice si sigue abierta y
// updated_at cuándo salió el último aviso.
const (
	Base             = "base"
	Jigd             = "jigd"
	Cola             = "cola"
	RespaldoAtrasado = "respaldo_atrasado"
	RespaldoFallido  = "respaldo_fallido"
	Disco            = "disco"
	Memoria          = "memoria"
	Certificado      = "certificado"
	Correo           = "correo"
	// Solo si la instalación los tiene.
	CertificadoJigd   = "certificado_jigd"
	CertificadoSitios = "certificado_sitios"
	Trabajos          = "trabajos"
	Indice            = "indice"
	RespaldoSitio     = "respaldo_sitio"
	FrenoDeJig        = "freno_de_jig" // solo se enseña: no está en las que avisan
)

// backupNever guarda desde cuándo no consta ningún respaldo: una instalación recién hecha aún no ha tenido ocasión.
const backupNever = "alerta:sin_respaldo_desde"

const (
	backupGrace  = 26 * time.Hour
	diskFullAt   = 80
	memoryLowAt  = 5 // % de memoria del servidor disponible
	certWarn     = 14 * 24 * time.Hour
	queueStuck   = 30 * time.Minute
	mailFailures = 3
	shortGrace   = 5 * time.Minute
	longGrace    = 10 * time.Minute
	checkEvery   = time.Minute
	// Lo que vuelve tras arreglarse se avisa otra vez pasado un día; lo que corta el servicio, pasada una hora.
	againDaily    = 24 * time.Hour
	againOutage   = time.Hour
	probeDeadline = 5 * time.Second
)

// OtroCertificado es un certificado además del de la dirección de jighub.
type OtroCertificado struct {
	Clave, Nombre string
	Vence         func(ctx context.Context) (time.Time, error)
}

// certificados son el de la dirección de jighub y los demás.
func (v *Vigia) certificados() []OtroCertificado {
	var out []OtroCertificado
	if v.Certificado != nil {
		out = append(out, OtroCertificado{Certificado, "Certificado", v.Certificado})
	}
	return append(out, v.Otros...)
}

// Respaldo es lo que dice la carpeta de estado de los respaldos (la misma lectura que /admin/respaldos).
type Respaldo struct {
	Known         bool // hay carpeta de estado
	Last          time.Time
	Late          bool // el último completo es viejo
	Failed        bool // el último intento no terminó bien
	RestoreFailed bool
	OffsiteFailed bool   // la última copia fuera de la máquina falló
	Room          string // lo que dice el respaldo del sitio que le queda; vacío: hay sitio
}

// Cartero envía un correo (*notify.Mailer).
type Cartero interface {
	Deliver(ctx context.Context, class notify.Class, to, subject, body string) error
}

// carteroDirecto manda sin tocar la base (*notify.Mailer).
type carteroDirecto interface {
	DeliverWithoutDatabase(to, subject, body string) error
}

// Vigia mira la instalación. Cada fuente que falte deja su comprobación en «sin dato».
type Vigia struct {
	Pool    *pgxpool.Pool
	Q       store.Querier
	BaseURL string

	Jigd      func(ctx context.Context) error
	ColaViva  func() bool // el supervisor de la cola
	Respaldos func(now time.Time) Respaldo
	Disco     func() (int, error) // % ocupado
	// JigSinFreno: la instalación avisa de que jigd.toml no trae disk_full_file; nil: no se sabe.
	JigSinFreno func() bool
	// DiscoAjeno: el correo del disco lo manda internal/espacio; aquí se enseña y va solo al webhook.
	DiscoAjeno  bool
	Memoria     func() (int, error)                          // % disponible
	Certificado func(ctx context.Context) (time.Time, error) // vencimiento del certificado de BaseURL; nil: no hay https
	// Otros son los demás certificados que hay que renovar (el de los sitios, el de jigd).
	Otros        []OtroCertificado
	CorreoFallos func() (int, time.Time) // envíos seguidos fallidos y desde cuándo; nil: sin correo

	Mail    Cartero                                                  // nil: no se manda correo
	Webhook func(ctx context.Context, key, title, body string) error // nil: no hay
	// Vigilante: el correo de avisos lo manda el vigilante del servidor (JIGHUB_ALERT_EMAIL).
	Vigilante bool
	// Latido avisa a un vigilante de fuera de que jighub sigue en pie; si deja de llegar, avisa él. nil: no hay.
	Latido func(ctx context.Context) error

	Now func() time.Time

	mu        sync.Mutex
	since     map[string]time.Time   // desde cuándo está mal lo que todavía no avisa
	admins    []string               // última lista conocida
	prefs     map[string]Preferencia // últimas preferencias leídas, para cuando la base no responde
	open      map[string]bool        // los avisos abiertos al empezar esta vuelta; nil: no se sabe
	baseTo    []string               // los elegidos para el aviso de la base, resueltos mientras respondía
	dbAlerted time.Time              // la base caída no se puede anotar en la base
}

func (v *Vigia) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

// Canales dice por dónde llegan los avisos. Vacío: nadie los recibe.
func (v *Vigia) Canales() []string {
	var out []string
	if v.Mail != nil {
		out = append(out, "correo a quien administra")
	}
	if v.Webhook != nil {
		out = append(out, "webhook")
	}
	if v.Vigilante {
		out = append(out, "vigilante del servidor")
	}
	return out
}

type hallazgo struct {
	Senal
	grace         time.Duration // cuánto tiene que seguir mal antes de avisar
	again         time.Duration // cuánto tras el último aviso puede volver a avisar si reaparece; 0: un día
	subject, body string
	noMail        bool
	noWebhook     bool
	soloPanel     bool        // se enseña y no se avisa
	para          []uuid.UUID // elegidos para el correo; vacío: todos los que administran
}

// segun aplica a h lo que la administración eligió para su comprobación. Silenciada no sale por ningún canal, y por eso
// tampoco toma turno.
func (h hallazgo) segun(p Preferencia, now time.Time) hallazgo {
	muted := p.Silenciada(now)
	h.noMail = h.noMail || p.SinCorreo || muted
	h.noWebhook = p.SinWebhook || muted
	h.para = p.Para
	return h
}

// Mirar es el estado de ahora. No escribe nada ni avisa a nadie.
func (v *Vigia) Mirar(ctx context.Context) []Senal {
	found, err := v.find(ctx, v.now(), false)
	if err != nil {
		slog.WarnContext(ctx, "salud: no se pudo mirar todo", "error", err)
	}
	var prefs map[string]Preferencia
	if len(found) > 1 { // con la base en pie
		if prefs, err = LeerPreferencias(ctx, v.Pool); err != nil {
			slog.WarnContext(ctx, "salud: no se pudieron leer los avisos elegidos", "error", err)
		}
	}
	now := v.now()
	out := make([]Senal, len(found))
	for i, h := range found {
		out[i] = h.Senal
		if p := prefs[h.Clave]; p.Silenciada(now) {
			until := p.Hasta.UTC()
			out[i].Silenciada = &until
		}
	}
	return out
}

// find mira cada comprobación. El fallo de una no tapa a las demás: queda en «sin dato» y se devuelve el error. record anota
// desde cuándo falta el primer respaldo.
func (v *Vigia) find(ctx context.Context, now time.Time, record bool) ([]hallazgo, error) {
	var failed []error
	var found []hallazgo
	add := func(h hallazgo) { found = append(found, h) }

	probe, cancel := context.WithTimeout(ctx, probeDeadline)
	defer cancel()
	if err := v.Pool.Ping(probe); err != nil {
		// Sin base no se puede mirar lo demás que la usa ni anotar avisos.
		add(hallazgo{Senal: Senal{Clave: Base, Nombre: "Base de datos", Estado: Mal, Detalle: "PostgreSQL no responde.",
			Remedio: "Mira que PostgreSQL esté en marcha y que tenga disco y memoria."}, grace: shortGrace, subject: "la base de datos no responde"})
		return found, nil
	}
	add(hallazgo{Senal: Senal{Clave: Base, Nombre: "Base de datos", Estado: Bien, Detalle: "Responde."}})

	if v.Jigd != nil {
		h := hallazgo{Senal: Senal{Clave: Jigd, Nombre: "jigd", Estado: Bien, Detalle: "Responde."}, grace: shortGrace, again: againOutage, subject: "jigd no responde"}
		if err := v.Jigd(probe); err != nil {
			h.Estado, h.Detalle = Mal, "No responde: no se puede ver, crear ni importar código."
			h.Remedio = "Mira que jigd esté en marcha y su registro."
		}
		add(h)
	}

	if h, err := v.queue(ctx, now); err != nil {
		failed = append(failed, err)
		add(unknown(Cola, "Cola de trabajos"))
	} else {
		add(h)
	}

	if al, err := v.discarded(ctx, now); err != nil {
		failed = append(failed, err)
		add(unknown(Trabajos, "Trabajos descartados"))
	} else {
		add(al)
	}

	if al, err := v.setAside(ctx, now); err != nil {
		failed = append(failed, err)
		add(unknown(Indice, "Índice del código"))
	} else {
		add(al)
	}

	var b Respaldo
	if v.Respaldos != nil {
		b = v.Respaldos(now)
	}
	if !b.Known {
		add(hallazgo{Senal: Senal{Clave: RespaldoAtrasado, Nombre: "Respaldo", Estado: SinDato,
			Detalle: "jighub no sabe si hay respaldos: no tiene dónde leer la marca del último.",
			Remedio: "Define JIGHUB_BACKUP_STATUS_DIR."}})
	} else {
		late, err := v.backupLate(ctx, now, b, record)
		if err != nil {
			failed = append(failed, err)
			add(unknown(RespaldoAtrasado, "Respaldo"))
		} else {
			add(late)
		}
		add(backupFailed(b))
		add(backupRoom(b))
	}

	if v.Disco != nil {
		if pct, err := v.Disco(); err != nil {
			failed = append(failed, fmt.Errorf("medir el disco: %w", err))
			add(unknown(Disco, "Disco"))
		} else {
			h := hallazgo{Senal: Senal{Clave: Disco, Nombre: "Disco", Estado: Bien, Detalle: fmt.Sprintf("Ocupado al %d %%.", pct)},
				subject: fmt.Sprintf("el disco está al %d %%", pct), noMail: v.DiscoAjeno}
			if pct >= diskFullAt {
				h.Estado = Mal
				h.Remedio = "Amplía el disco o libera espacio antes de que se llene."
				h.body = fmt.Sprintf("El disco donde jighub guarda sus datos está al %d %%.", pct)
			}
			add(h)
		}
	}

	if v.JigSinFreno != nil && v.JigSinFreno() {
		add(hallazgo{Senal: Senal{Clave: FrenoDeJig, Nombre: "Freno de disco de jig", Estado: Mal,
			Detalle: "jigd.toml no trae disk_full_file: con el disco lleno jig sigue aceptando subidas directas.",
			Remedio: "Actualiza con un paquete con jig 309 o más: el instalador lo añade."}, soloPanel: true})
	}

	if v.Memoria != nil {
		if free, err := v.Memoria(); err != nil {
			add(unknown(Memoria, "Memoria"))
		} else {
			h := hallazgo{Senal: Senal{Clave: Memoria, Nombre: "Memoria", Estado: Bien, Detalle: fmt.Sprintf("Queda libre el %d %% de la memoria del servidor.", free)},
				grace: longGrace, subject: "queda poca memoria"}
			if free < memoryLowAt {
				h.Estado = Mal
				h.Remedio = "Mira qué proceso la ocupa; si es normal, amplía la memoria del servidor."
			}
			add(h)
		}
	}

	for _, c := range v.certificados() {
		add(certificate(probe, now, c))
	}

	if v.CorreoFallos != nil {
		n, since := v.CorreoFallos()
		h := hallazgo{Senal: Senal{Clave: Correo, Nombre: "Correo saliente", Estado: Bien, Detalle: "Sin fallos seguidos."},
			grace: longGrace, subject: "el correo no está saliendo"}
		if n >= mailFailures {
			h.Estado = Mal
			h.Detalle = fmt.Sprintf("Los últimos %d envíos han fallado, desde el %s UTC.", n, since.UTC().Format("2006-01-02 15:04"))
			h.Remedio = "Mira el registro de jighub y prueba con «jighub admin comprobar --correo tu@dirección»."
		}
		add(h)
	}
	return found, errors.Join(failed...)
}

func unknown(key, name string) hallazgo {
	return hallazgo{Senal: Senal{Clave: key, Nombre: name, Estado: SinDato, Detalle: "No se pudo comprobar; el motivo está en el registro."}}
}

// queue mira que la cola esté arrancada, que no haya trabajos esperando demasiado y que las pasadas periódicas de los agentes
// terminen (jobs.PlazoPeriodico). Las entregas de webhooks se atascan por culpa de quien las recibe.
func (v *Vigia) queue(ctx context.Context, now time.Time) (hallazgo, error) {
	h := hallazgo{Senal: Senal{Clave: Cola, Nombre: "Cola de trabajos", Estado: Bien, Detalle: "Trabajando."},
		grace: shortGrace, again: againOutage, subject: "la cola de trabajos no avanza"}
	const remedy = "Mira el registro de jighub y «jighub admin colas»."
	if v.ColaViva != nil && !v.ColaViva() {
		h.Estado, h.Detalle, h.Remedio = Mal, "La cola está parada: no salen correos ni se hacen los trabajos de fondo.", remedy
		return h, nil
	}
	var n int64
	if err := v.Pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE state = 'available' AND queue <> $1 AND scheduled_at < $2`,
		jobs.QueueWebhooks, now.Add(-queueStuck)).Scan(&n); err != nil {
		return h, err
	}
	if n > 0 {
		h.Estado, h.Remedio = Mal, remedy
		h.Detalle = fmt.Sprintf("Trabajos esperando más de %d minutos: %d.", int(queueStuck.Minutes()), n)
		return h, nil
	}
	stopped, err := v.stoppedPeriodic(ctx, now)
	if err != nil {
		return h, err
	}
	if len(stopped) > 0 {
		h.Estado, h.Remedio = Mal, remedy
		h.Detalle = "Trabajos periódicos que no terminan una pasada: " + strings.Join(stopped, ", ") + "."
	}
	return h, nil
}

// stoppedPeriodic son los periódicos con una pasada sin terminar desde hace más que su plazo.
func (v *Vigia) stoppedPeriodic(ctx context.Context, now time.Time) ([]string, error) {
	var kinds []string
	var limits []float64
	for kind, limit := range jobs.PlazoPeriodico {
		kinds, limits = append(kinds, kind), append(limits, limit.Seconds())
	}
	rows, err := v.Pool.Query(ctx, `SELECT DISTINCT j.kind FROM river_job j
		JOIN unnest($1::text[], $2::float8[]) AS p(kind, secs) ON p.kind = j.kind
		WHERE j.state IN ('available', 'pending', 'running', 'retryable', 'scheduled')
		  AND j.created_at < $3::timestamptz - make_interval(secs => p.secs)
		ORDER BY 1`, kinds, limits, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func certificate(ctx context.Context, now time.Time, c OtroCertificado) hallazgo {
	h := hallazgo{Senal: Senal{Clave: c.Clave, Nombre: c.Nombre}, grace: longGrace,
		subject: "el " + strings.ToLower(c.Nombre[:1]) + c.Nombre[1:] + " está por vencer o no vale"}
	const remedy = "Mira por qué no se renueva."
	until, err := c.Vence(ctx)
	switch {
	case errors.Is(err, ErrCertificado):
		h.Estado, h.Detalle, h.Remedio = Mal, "El certificado que se sirve no es de ese nombre.", remedy
	case err != nil:
		h.Estado, h.Detalle = SinDato, "No se llega a esa dirección desde el propio servidor."
	case until.Before(now):
		h.Estado, h.Detalle, h.Remedio = Mal, "El certificado venció el "+until.UTC().Format("2006-01-02")+".", remedy
	case until.Sub(now) < certWarn:
		h.Estado, h.Remedio = Mal, remedy
		h.Detalle = fmt.Sprintf("Al certificado le quedan %d días.", int(until.Sub(now).Hours()/24))
	default:
		h.Estado, h.Detalle = Bien, "Vale hasta el "+until.UTC().Format("2006-01-02")+"."
	}
	return h
}

func (v *Vigia) backupLate(ctx context.Context, now time.Time, b Respaldo, record bool) (hallazgo, error) {
	al := hallazgo{Senal: Senal{Clave: RespaldoAtrasado, Nombre: "Respaldo", Estado: Bien}, subject: "el respaldo está atrasado"}
	const remedy = "Mira Administración, Respaldos, y el registro del respaldo."
	if !b.Last.IsZero() {
		when := b.Last.UTC().Format("2006-01-02 15:04")
		al.Detalle = "El último completo es del " + when + " UTC."
		if b.Late {
			al.Estado, al.Remedio = Mal, remedy
			al.body = "El último respaldo completo es del " + when + " UTC."
		}
		if record {
			if _, err := v.Pool.Exec(ctx, `DELETE FROM instance_settings WHERE key = $1`, backupNever); err != nil {
				return al, err
			}
		}
		return al, nil
	}
	al.Estado, al.Detalle, al.Remedio = Mal, "No consta ningún respaldo completo.", remedy
	if !record {
		return al, nil
	}
	if _, err := v.Pool.Exec(ctx, `INSERT INTO instance_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`,
		backupNever, strconv.FormatInt(now.Unix(), 10)); err != nil {
		return al, err
	}
	var value string
	if err := v.Pool.QueryRow(ctx, `SELECT value FROM instance_settings WHERE key = $1`, backupNever).Scan(&value); err != nil {
		return al, err
	}
	since, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return al, err
	}
	if now.Sub(time.Unix(since, 0)) < backupGrace {
		al.Estado = SinDato // todavía no ha tenido ocasión
	}
	return al, nil
}

func backupFailed(b Respaldo) hallazgo {
	var what []string
	if b.Failed {
		what = append(what, "El último intento de respaldo no terminó bien.")
	}
	if b.RestoreFailed {
		what = append(what, "La última restauración de prueba falló.")
	}
	if b.OffsiteFailed {
		what = append(what, "La última copia fuera de esta máquina falló: esa copia solo está aquí.")
	}
	h := hallazgo{Senal: Senal{Clave: RespaldoFallido, Nombre: "Último respaldo y restauración", Estado: Bien, Detalle: "Sin fallos."},
		subject: "el respaldo ha fallado"}
	if len(what) > 0 {
		h.Estado, h.Detalle, h.Remedio = Mal, strings.Join(what, " "), "El motivo está en el registro del respaldo."
	}
	return h
}

// backupRoom avisa antes de que un respaldo deje de caber.
func backupRoom(b Respaldo) hallazgo {
	h := hallazgo{Senal: Senal{Clave: RespaldoSitio, Nombre: "Sitio para respaldos", Estado: Bien, Detalle: "Hay sitio."},
		subject: "se acaba el sitio para los respaldos"}
	if b.Room != "" {
		h.Estado, h.Detalle, h.Remedio = Mal, "El respaldo dice: "+b.Room+".", "Amplía el disco de los respaldos o guarda menos copias (BACKUP_KEEP)."
	}
	return h
}

// setAside cuenta los cambios que el índice apartó en el último día (index.SetAside). El proyecto y el @N están en el registro.
func (v *Vigia) setAside(ctx context.Context, now time.Time) (hallazgo, error) {
	al := hallazgo{Senal: Senal{Clave: Indice, Nombre: "Índice del código", Estado: Bien, Detalle: "Ningún cambio apartado en las últimas 24 horas."},
		subject: "hay cambios que no se pudieron indexar"}
	var n int64
	if err := v.Pool.QueryRow(ctx, `SELECT count(*) FROM instance_settings WHERE starts_with(key, $1) AND updated_at > $2`,
		index.PrefijoApartado, now.Add(-24*time.Hour)).Scan(&n); err != nil {
		return al, err
	}
	if n > 0 {
		al.Estado, al.Remedio = Mal, "Busca «cambio apartado» en el registro de jighub: dice el proyecto y el @N."
		al.Detalle = fmt.Sprintf("Cambios que no se pudieron indexar en las últimas 24 horas: %d.", n)
		al.body = al.Detalle + " El resto del índice sigue al día."
	}
	return al, nil
}

// discarded cuenta por tipo lo descartado en el último día. Las entregas de webhooks fallan por culpa de quien las recibe. No
// lleva argumentos ni errores: pueden nombrar a personas.
func (v *Vigia) discarded(ctx context.Context, now time.Time) (hallazgo, error) {
	al := hallazgo{Senal: Senal{Clave: Trabajos, Nombre: "Trabajos descartados", Estado: Bien, Detalle: "Ninguno en las últimas 24 horas."},
		subject: "hay trabajos de fondo descartados"}
	rows, err := v.Pool.Query(ctx, `SELECT kind, count(*) FROM river_job WHERE state = 'discarded' AND queue <> $1 AND finalized_at > $2
		GROUP BY kind ORDER BY kind`, jobs.QueueWebhooks, now.Add(-24*time.Hour))
	if err != nil {
		return al, err
	}
	var lines strings.Builder
	var kind string
	var n, total int64
	if _, err := pgx.ForEachRow(rows, []any{&kind, &n}, func() error {
		fmt.Fprintf(&lines, "- %s: %d\n", kind, n)
		total += n
		return nil
	}); err != nil {
		return al, err
	}
	if total > 0 {
		al.Estado, al.Remedio = Mal, "Míralos y reinténtalos con «jighub admin colas»."
		al.Detalle = fmt.Sprintf("Agotaron sus intentos en las últimas 24 horas: %d.", total)
		al.body = "Trabajos que agotaron sus intentos en las últimas 24 horas:\n\n" + strings.TrimRight(lines.String(), "\n")
	}
	return al, nil
}

// Revisar mira todo y avisa de lo que toque: un aviso por problema, uno por semana mientras siga igual y otro cuando se
// arregla.
func (v *Vigia) Revisar(ctx context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	found, err := v.find(ctx, now, true)
	failed := []error{err}
	// Con la base caída no late: el vigilante de fuera también tiene que enterarse.
	if v.Latido != nil && len(found) > 0 && !(found[0].Clave == Base && found[0].Estado == Mal) {
		if err := v.Latido(ctx); err != nil {
			failed = append(failed, fmt.Errorf("latido: %w", err))
		}
	}
	if v.since == nil {
		v.since = map[string]time.Time{}
	}
	v.open = nil
	if len(found) > 1 { // con la base en pie
		if prefs, err := LeerPreferencias(ctx, v.Pool); err != nil {
			failed = append(failed, fmt.Errorf("leer los avisos elegidos: %w", err))
		} else {
			v.prefs = prefs
		}
		if v.open, err = v.openAlerts(ctx); err != nil {
			failed = append(failed, fmt.Errorf("leer los avisos abiertos: %w", err))
		}
	}
	for _, h := range found {
		if h.Estado == SinDato || h.soloPanel {
			continue
		}
		h = h.segun(v.prefs[h.Clave], now)
		open := h.Estado == Mal
		if open {
			first, seen := v.since[h.Clave]
			if !seen {
				first = now
				v.since[h.Clave] = now
			}
			if now.Sub(first) < h.grace {
				continue
			}
		} else {
			delete(v.since, h.Clave)
		}
		if h.Clave == Base {
			to := v.admins
			if len(v.baseTo) > 0 {
				to = v.baseTo
			}
			switch {
			case open:
				failed = append(failed, v.tellDatabase(ctx, now, h, to))
			case !v.dbAlerted.IsZero():
				v.dbAlerted = time.Time{}
				_, err := v.send(ctx, h, to, v.recoveredSubject(h), v.recoveredBody(h))
				failed = append(failed, err)
			}
			continue
		}
		if err := v.tell(ctx, now, h, open); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", h.Clave, err))
		}
	}
	if v.Mail != nil && (len(found) > 1) { // con la base en pie
		// Si una lectura falla se conserva la lista anterior, que es la que se usará con la base caída.
		if admins, err := v.Q.ListInstanceAdminMails(ctx); err != nil {
			failed = append(failed, fmt.Errorf("leer quién administra: %w", err))
		} else {
			v.admins = admins
		}
		if ids := v.prefs[Base].Para; len(ids) == 0 {
			v.baseTo = nil
		} else if mails, err := correosDe(ctx, v.Pool, ids); err != nil {
			failed = append(failed, fmt.Errorf("leer a quién avisar de la base: %w", err))
		} else {
			v.baseTo = mails
		}
	}
	return errors.Join(failed...)
}

// host es cómo se nombra esta instalación en el asunto.
func (v *Vigia) host() string {
	if u, err := url.Parse(v.BaseURL); err == nil && u.Host != "" {
		return u.Host
	}
	return v.BaseURL
}

func (v *Vigia) recoveredSubject(h hallazgo) string {
	return "jighub: " + strings.ToLower(h.Nombre[:1]) + h.Nombre[1:] + " vuelve a estar bien en " + v.host()
}

func (v *Vigia) recoveredBody(h hallazgo) string {
	return h.Detalle + "\n\nCómo va la instalación: " + v.BaseURL + "/admin\n"
}

// message arma el asunto y el cuerpo de un aviso.
func (v *Vigia) message(h hallazgo) (subject, body string) {
	body = h.body
	if body == "" {
		body = h.Detalle
	}
	if h.Remedio != "" {
		body += "\n\n" + h.Remedio
	}
	body += "\n\nCómo va la instalación: " + v.BaseURL + "/admin\nMientras siga igual, este aviso se repite una vez por semana.\n"
	return "jighub: " + h.subject + " en " + v.host(), body
}

// tellDatabase avisa de que la base no responde. Sin ella no hay dónde anotar el turno ni el cupo del correo: se recuerda en
// memoria y, si el correo no sale, queda el webhook.
func (v *Vigia) tellDatabase(ctx context.Context, now time.Time, h hallazgo, to []string) error {
	if !v.dbAlerted.IsZero() && now.Sub(v.dbAlerted) < 24*time.Hour {
		return nil
	}
	subject, body := v.message(h)
	sent, err := v.send(ctx, h, to, subject, body)
	if sent {
		v.dbAlerted = now
		return nil
	}
	return err
}

// send manda por los canales que haya. sent: salió por alguno. err: algo falló y tiene sentido repetirlo.
func (v *Vigia) send(ctx context.Context, h hallazgo, admins []string, subject, body string) (sent bool, failed error) {
	if v.Webhook != nil && !h.noWebhook {
		if err := v.Webhook(ctx, h.Clave, subject, body); err != nil {
			failed = fmt.Errorf("webhook de avisos: %w", err)
		} else {
			sent = true
		}
	}
	if v.Mail == nil || h.noMail {
		return sent, failed
	}
	deliver := func(to string) error { return v.Mail.Deliver(ctx, notify.ClassSecurity, to, subject, body) }
	// Con la base caída no hay cupo ni supresiones que consultar.
	if direct, ok := v.Mail.(carteroDirecto); ok && h.Clave == Base && h.Estado == Mal {
		deliver = func(to string) error { return direct.DeliverWithoutDatabase(to, subject, body) }
	}
	for _, to := range admins {
		switch err := deliver(to); {
		case err == nil:
			sent = true
		case errors.Is(err, notify.ErrMailOff), notify.Definitivo(err):
		default:
			failed = err
		}
	}
	return sent, failed
}

// openAlerts son las claves con un aviso sin cerrar. Sin poder leerlas, nil: se intenta cerrar cada una.
func (v *Vigia) openAlerts(ctx context.Context) (map[string]bool, error) {
	rows, err := v.Pool.Query(ctx, `SELECT key FROM instance_settings WHERE starts_with(key, 'alerta:') AND value <> ''`)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	open := make(map[string]bool, len(keys))
	for _, k := range keys {
		open[k] = true
	}
	return open, nil
}

// tell envía el aviso de un problema abierto si toca, o lo cierra y dice que ya está.
func (v *Vigia) tell(ctx context.Context, now time.Time, h hallazgo, open bool) error {
	key := "alerta:" + h.Clave
	if !open {
		if v.open != nil && !v.open[key] {
			return nil
		}
		// updated_at no se toca: si vuelve antes de un día desde el último aviso, espera.
		tag, err := v.Pool.Exec(ctx, `UPDATE instance_settings SET value = '' WHERE key = $1 AND value <> ''`, key)
		// El contador del correo vuelve a cero al reiniciar y lo descartado caduca solo: que dejen de salir no dice que se
		// haya arreglado.
		if err != nil || tag.RowsAffected() == 0 || h.Clave == Correo || h.Clave == Trabajos || h.Clave == Indice {
			return err
		}
		return v.tellRecovered(ctx, h, key)
	}
	admins, err := v.recipients(ctx, h)
	if err != nil {
		return err
	}
	if len(admins) == 0 && (v.Webhook == nil || h.noWebhook) {
		return nil
	}
	again := h.again
	if again == 0 {
		again = againDaily
	}
	// El turno se toma antes de enviar y en una sola sentencia.
	tag, err := v.Pool.Exec(ctx, `INSERT INTO instance_settings (key, value, updated_at) VALUES ($1, 'abierto', $2)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
		WHERE instance_settings.updated_at <= excluded.updated_at - interval '7 days'
			OR (instance_settings.value = '' AND instance_settings.updated_at <= excluded.updated_at - make_interval(secs => $3::float8))`, key, now, again.Seconds())
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	subject, body := v.message(h)
	sent, failed := v.send(ctx, h, admins, subject, body)
	if sent || failed == nil {
		return nil
	}
	// No salió a nadie: se suelta el turno para la vuelta siguiente.
	if _, err := v.Pool.Exec(ctx, `DELETE FROM instance_settings WHERE key = $1`, key); err != nil {
		return err
	}
	if errors.Is(failed, notify.ErrDailyLimit) || errors.Is(failed, notify.ErrEspera) {
		return nil
	}
	return failed
}

// recipients son las direcciones a las que va el correo de este aviso.
func (v *Vigia) recipients(ctx context.Context, h hallazgo) ([]string, error) {
	if v.Mail == nil || h.noMail {
		return nil, nil
	}
	if len(h.para) > 0 {
		mails, err := correosDe(ctx, v.Pool, h.para)
		// Si ninguno de los elegidos sigue administrando, el aviso no se pierde: va a todos.
		if err != nil || len(mails) > 0 {
			return mails, err
		}
	}
	return v.Q.ListInstanceAdminMails(ctx)
}

// tellRecovered dice que un problema del que se avisó ya no está. Si no sale a nadie, queda abierto y se repite.
func (v *Vigia) tellRecovered(ctx context.Context, h hallazgo, key string) error {
	admins, err := v.recipients(ctx, h)
	if err != nil {
		return err
	}
	sent, failed := v.send(ctx, h, admins, v.recoveredSubject(h), v.recoveredBody(h))
	if sent || failed == nil {
		return nil
	}
	if _, err := v.Pool.Exec(ctx, `UPDATE instance_settings SET value = 'abierto' WHERE key = $1`, key); err != nil {
		return err
	}
	if errors.Is(failed, notify.ErrDailyLimit) || errors.Is(failed, notify.ErrEspera) {
		return nil
	}
	return failed
}

// Run revisa cada minuto hasta que ctx termina. Va fuera de la cola de trabajos para poder avisar de que la cola está parada.
// lider dice si a este proceso le toca el trabajo de fondo (nil: siempre).
func (v *Vigia) Run(ctx context.Context, lider func() bool) {
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if lider != nil && !lider() {
			continue
		}
		turn, cancel := context.WithTimeout(ctx, checkEvery)
		if err := v.Revisar(turn); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "avisos a la administración: no se pudieron revisar", "error", err)
		}
		cancel()
	}
}
