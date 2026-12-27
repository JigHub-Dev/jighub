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

	"jighub/internal/authz"
	"jighub/internal/deps/osv"
	"jighub/internal/idioma"
	"jighub/internal/index"
	"jighub/internal/jobs"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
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
	// Detalle y Remedio van en español (API, órdenes y webhook); la web y el correo los escriben en el idioma de quien lee.
	detalle, remedio *frase
}

// frase es un texto, con sus datos, que se escribe en el idioma de quien lo lee.
type frase func(context.Context) string

func enEspanol() context.Context { return idioma.Con(context.Background(), string(idioma.ES)) }

func fija(t idioma.Texto) frase { return t.T }

// juntas escribe varias frases seguidas.
func juntas(fs ...frase) frase {
	return func(ctx context.Context) string {
		said := make([]string, len(fs))
		for i, f := range fs {
			said[i] = f(ctx)
		}
		return strings.Join(said, " ")
	}
}

func con[A any](t idioma.Con1[A], a A) frase {
	return func(ctx context.Context) string { return t.T(ctx, a) }
}

func (s *Senal) dice(f frase) { s.Detalle, s.detalle = f(enEspanol()), &f }

func (s *Senal) arregla(f frase) { s.Remedio, s.remedio = f(enEspanol()), &f }

// NombreIn es Nombre en el idioma de ctx.
func (s Senal) NombreIn(ctx context.Context) string {
	switch s.Clave {
	case FrenoDeJig:
		return textos.OrgGSaludFrenoDisco.T(ctx)
	case Buscador:
		return textos.OrgGSaludBuscador.T(ctx)
	}
	if name := NombreIn(ctx, s.Clave); name != s.Clave {
		return name
	}
	return s.Nombre
}

// DetalleIn es Detalle en el idioma de ctx.
func (s Senal) DetalleIn(ctx context.Context) string {
	if s.detalle == nil {
		return s.Detalle
	}
	return (*s.detalle)(ctx)
}

// RemedioIn es Remedio en el idioma de ctx.
func (s Senal) RemedioIn(ctx context.Context) string {
	if s.remedio == nil {
		return s.Remedio
	}
	return (*s.remedio)(ctx)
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
	Vulnerabilidades  = "vulnerabilidades"
	Indice            = "indice"
	RespaldoSitio     = "respaldo_sitio"
	Danado            = "danado"
	FrenoDeJig        = "freno_de_jig" // solo se enseña: no está en las que avisan
	Buscador          = "buscador"     // también
)

// backupNever guarda desde cuándo no consta ningún respaldo: una instalación recién hecha aún no ha tenido ocasión.
const backupNever = "alerta:sin_respaldo_desde"

const (
	backupGrace  = 26 * time.Hour
	diskFullAt   = 80
	diskCritical = 95 // lleno o a punto
	// Cuánto se enseña que PostgreSQL dijo no tener disco: respondiendo, se repite con cada escritura que falla; parado, es lo
	// último que se supo de él.
	noRoomRecent = 10 * time.Minute
	noRoomDown   = 24 * time.Hour
	memoryLowAt  = 5 // % de memoria del servidor disponible
	certWarn     = 14 * 24 * time.Hour
	queueStuck   = 30 * time.Minute
	mailFailures = 3
	damagedFor   = 24 * time.Hour // cuánto se enseña tras la última vez que jig dio con algo dañado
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
	// BaseSinSitio es la última vez que PostgreSQL contestó que no le queda disco (db.DiskFullAt). nil: no se sabe.
	BaseSinSitio func() time.Time
	// JigSinFreno: la instalación avisa de que jigd.toml no trae disk_full_file; nil: no se sabe.
	JigSinFreno func() bool
	// Buscador dice si el motor atiende la búsqueda de código que JIGHUB_CODE_SEARCH le pide. nil: no se le pide.
	Buscador func(ctx context.Context) (bool, error)
	// Danado es la última vez que jig encontró dañado algo guardado; cero, ninguna. nil: no se sabe.
	Danado func() time.Time
	// DiscoAjeno: el correo del disco lo manda internal/espacio; aquí se enseña y va solo al webhook.
	DiscoAjeno  bool
	Memoria     func() (int, error)                          // % disponible
	Certificado func(ctx context.Context) (time.Time, error) // vencimiento del certificado de BaseURL; nil: no hay https
	// OSVFallos son los ecosistemas de avisos que no se pudieron poner al día; nil: las descargas están apagadas.
	OSVFallos func(ctx context.Context) ([]osv.Failure, error)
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
	idiomas   map[string]string      // el idioma de cada correo que administra; el que no está, el de fábrica
}

func (v *Vigia) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

// Canales dice por dónde llegan los avisos. Vacío: nadie los recibe.
func (v *Vigia) Canales() []string { return v.CanalesIn(enEspanol()) }

// CanalesIn es Canales en el idioma de ctx.
func (v *Vigia) CanalesIn(ctx context.Context) []string {
	var out []string
	if v.Mail != nil {
		out = append(out, textos.OrgGSaludCanalCorreo.T(ctx))
	}
	if v.Webhook != nil {
		out = append(out, "webhook")
	}
	if v.Vigilante {
		out = append(out, textos.OrgGSaludCanalVigilante.T(ctx))
	}
	return out
}

type hallazgo struct {
	Senal
	grace         time.Duration // cuánto tiene que seguir mal antes de avisar
	again         time.Duration // cuánto tras el último aviso puede volver a avisar si reaparece; 0: un día
	subject, body frase         // body nil: el detalle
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
		slog.WarnContext(ctx, "salud: no se pudo mirar todo", "error", err) // idioma: no (error interno y registro)
	}
	var prefs map[string]Preferencia
	if len(found) > 1 { // con la base en pie
		if prefs, err = LeerPreferencias(ctx, v.Pool); err != nil {
			slog.WarnContext(ctx, "salud: no se pudieron leer los avisos elegidos", "error", err) // idioma: no (error interno y registro)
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
		h := hallazgo{Senal: Senal{Clave: Base, Nombre: "Base de datos", Estado: Mal}, grace: shortGrace, subject: fija(textos.OrgGSaludBaseAsunto)} // idioma: no (NombreIn lo traduce)
		h.dice(fija(textos.OrgGSaludBaseMal))
		// Con el disco lleno la base se para, y sin ella este es el único aviso que sale: tiene que decirlo.
		var steps []frase
		if at := v.sinSitio(now, noRoomDown); !at.IsZero() {
			steps = append(steps, dijoSinSitio(at), fija(textos.OrgGSaludDiscoBaseRemedio))
		} else if pct, err := v.ocupado(); err == nil && pct >= diskCritical {
			steps = append(steps, con(textos.OrgGSaludDiscoCuerpo, pct), fija(textos.OrgGSaludDiscoLleno))
		}
		h.arregla(juntas(append(steps, fija(textos.OrgGSaludBaseRemedio))...))
		add(h)
		return found, nil
	}
	up := hallazgo{Senal: Senal{Clave: Base, Nombre: "Base de datos", Estado: Bien}} // idioma: no (NombreIn lo traduce)
	up.dice(fija(textos.OrgGSaludResponde))
	add(up)

	if v.Jigd != nil {
		h := hallazgo{Senal: Senal{Clave: Jigd, Nombre: "jigd", Estado: Bien}, grace: shortGrace, again: againOutage, subject: fija(textos.OrgGSaludJigdAsunto)} // idioma: no (NombreIn lo traduce)
		h.dice(fija(textos.OrgGSaludResponde))
		if err := v.Jigd(probe); err != nil {
			h.Estado = Mal
			h.dice(fija(textos.OrgGSaludJigdMal))
			h.arregla(fija(textos.OrgGSaludJigdRemedio))
		}
		add(h)
	}

	if h, err := v.queue(ctx, now); err != nil {
		failed = append(failed, err)
		add(unknown(Cola, "Cola de trabajos")) // idioma: no (NombreIn lo traduce)
	} else {
		add(h)
	}

	if al, err := v.discarded(ctx, now); err != nil {
		failed = append(failed, err)
		add(unknown(Trabajos, "Trabajos descartados")) // idioma: no (NombreIn lo traduce)
	} else {
		add(al)
	}

	if al, err := v.setAside(ctx, now); err != nil {
		failed = append(failed, err)
		add(unknown(Indice, "Índice del código")) // idioma: no (NombreIn lo traduce)
	} else {
		add(al)
	}

	if v.OSVFallos != nil {
		if broken, err := v.OSVFallos(ctx); err != nil {
			failed = append(failed, err)
			add(unknown(Vulnerabilidades, "Base de vulnerabilidades")) // idioma: no (NombreIn lo traduce)
		} else {
			add(vulnerabilities(broken))
		}
	}

	var b Respaldo
	if v.Respaldos != nil {
		b = v.Respaldos(now)
	}
	if !b.Known {
		h := hallazgo{Senal: Senal{Clave: RespaldoAtrasado, Nombre: "Respaldo", Estado: SinDato}} // idioma: no (NombreIn lo traduce)
		h.dice(fija(textos.OrgGSaludSinRespaldos))
		h.arregla(fija(textos.OrgGSaludDefine))
		add(h)
	} else {
		late, err := v.backupLate(ctx, now, b, record)
		if err != nil {
			failed = append(failed, err)
			add(unknown(RespaldoAtrasado, "Respaldo")) // idioma: no (NombreIn lo traduce)
		} else {
			add(late)
		}
		add(backupFailed(b))
		add(backupRoom(b))
	}

	if h, ok, err := v.disco(now); ok {
		if err != nil {
			failed = append(failed, fmt.Errorf("medir el disco: %w", err)) // idioma: no (error interno y registro)
		}
		add(h)
	}

	if v.Danado != nil {
		h := hallazgo{Senal: Senal{Clave: Danado, Nombre: "Código guardado", Estado: Bien}, subject: fija(textos.OrgGSaludDanadoAsunto)} // idioma: no (NombreIn lo traduce)
		h.dice(fija(textos.OrgGSaludDanadoBien))
		if at := v.Danado(); !at.IsZero() && now.Sub(at) < damagedFor {
			h.Estado = Mal
			h.dice(fija(textos.OrgGSaludDanadoMal))
			h.arregla(fija(textos.OrgGSaludDanadoRemedio))
		}
		add(h)
	}

	if v.JigSinFreno != nil && v.JigSinFreno() {
		h := hallazgo{Senal: Senal{Clave: FrenoDeJig, Nombre: textos.OrgGSaludFrenoDisco.T(enEspanol()), Estado: Mal}, soloPanel: true}
		h.dice(fija(textos.OrgGSaludFrenoDetalle))
		h.arregla(fija(textos.OrgGSaludFrenoRemedio))
		add(h)
	}

	if v.Buscador != nil {
		// Si el motor no contesta ya lo dice su comprobación.
		if serves, err := v.Buscador(probe); err == nil && !serves {
			h := hallazgo{Senal: Senal{Clave: Buscador, Nombre: textos.OrgGSaludBuscador.T(enEspanol()), Estado: Mal}, soloPanel: true}
			h.dice(fija(textos.OrgGSaludBuscadorDetalle))
			h.arregla(fija(textos.OrgGSaludBuscadorRemedio))
			add(h)
		}
	}

	if v.Memoria != nil {
		if free, err := v.Memoria(); err != nil {
			add(unknown(Memoria, "Memoria")) // idioma: no (NombreIn lo traduce)
		} else {
			h := hallazgo{Senal: Senal{Clave: Memoria, Nombre: "Memoria", Estado: Bien}, // idioma: no (NombreIn lo traduce)
				grace: longGrace, subject: fija(textos.OrgGSaludMemoriaAsunto)}
			h.dice(con(textos.OrgGSaludMemoriaLibre, free))
			if free < memoryLowAt {
				h.Estado = Mal
				h.arregla(fija(textos.OrgGSaludMemoriaRemedio))
			}
			add(h)
		}
	}

	for _, c := range v.certificados() {
		add(certificate(probe, now, c))
	}

	if v.CorreoFallos != nil {
		n, since := v.CorreoFallos()
		h := hallazgo{Senal: Senal{Clave: Correo, Nombre: "Correo saliente", Estado: Bien}, // idioma: no (NombreIn lo traduce)
			grace: longGrace, subject: fija(textos.OrgGSaludCorreoAsunto)}
		h.dice(fija(textos.OrgGSaludCorreoBien))
		if n >= mailFailures {
			h.Estado = Mal
			from := since.UTC().Format("2006-01-02 15:04")
			h.dice(func(ctx context.Context) string { return textos.OrgGSaludCorreoMal.T(ctx, n, from) })
			h.arregla(fija(textos.OrgGSaludCorreoRemedio))
		}
		add(h)
	}
	return found, errors.Join(failed...)
}

// ocupado es el % del disco de los datos; sin quien lo mida, 0.
func (v *Vigia) ocupado() (int, error) {
	if v.Disco == nil {
		return 0, nil
	}
	return v.Disco()
}

// sinSitio es cuándo dijo PostgreSQL que no le queda disco, si fue hace menos de window; si no, cero.
func (v *Vigia) sinSitio(now time.Time, window time.Duration) time.Time {
	if v.BaseSinSitio != nil {
		if at := v.BaseSinSitio(); !at.IsZero() && now.Sub(at) < window {
			return at
		}
	}
	return time.Time{}
}

func dijoSinSitio(at time.Time) frase {
	return con(textos.OrgGSaludDiscoBaseMal, at.UTC().Format("2006-01-02 15:04"))
}

// disco es la comprobación del disco: el de los datos de jighub y, cuando PostgreSQL lo ha dicho, el suyo. No toca la base.
// ok es falso si no hay nada que mirar.
func (v *Vigia) disco(now time.Time) (h hallazgo, ok bool, err error) {
	said := v.sinSitio(now, noRoomRecent)
	if v.Disco == nil && said.IsZero() {
		return h, false, nil
	}
	pct, err := v.ocupado()
	if err != nil && said.IsZero() {
		return unknown(Disco, "Disco"), true, err // idioma: no (NombreIn lo traduce)
	}
	h = hallazgo{Senal: Senal{Clave: Disco, Nombre: "Disco", Estado: Bien}, // idioma: no (NombreIn lo traduce)
		subject: con(textos.OrgGSaludDiscoAsunto, pct), noMail: v.DiscoAjeno}
	h.dice(con(textos.OrgGSaludDiscoOcupado, pct))
	if !said.IsZero() {
		h.Estado = Mal
		// Del disco de PostgreSQL no avisa nadie más (DiscoAjeno solo mira el de los datos).
		h.subject, h.noMail = fija(textos.OrgGSaludDiscoBaseAsunto), false
		h.dice(dijoSinSitio(said))
		h.arregla(fija(textos.OrgGSaludDiscoBaseRemedio))
		return h, true, err
	}
	if pct >= diskFullAt {
		h.Estado = Mal
		h.arregla(fija(textos.OrgGSaludDiscoRemedio))
		if pct >= diskCritical {
			h.arregla(fija(textos.OrgGSaludDiscoLleno))
		}
		if authz.DiskFull() {
			h.arregla(fija(textos.OrgGSaludDiscoFrenado))
		}
		h.body = con(textos.OrgGSaludDiscoCuerpo, pct)
	}
	return h, true, nil
}

// SondaDisco es lo que dicen /salud y /listo del disco: «ok», «casi lleno» o «lleno», y qué hacer. Vacío: no se puede saber.
// No toca la base.
func (v *Vigia) SondaDisco() (estado, queHacer string) {
	now := v.now()
	h, ok, err := v.disco(now)
	if !ok || h.Estado == SinDato {
		return "", ""
	}
	pct, _ := v.ocupado()
	switch {
	case !v.sinSitio(now, noRoomRecent).IsZero(), err == nil && pct >= diskCritical:
		return "lleno", h.Remedio // idioma: no, lo leen programas
	case authz.DiskFull():
		return "casi lleno", textos.OrgGSaludDiscoFrenado.T(enEspanol()) // idioma: no, lo leen programas
	case h.Estado == Mal:
		return "casi lleno", h.Remedio // idioma: no, lo leen programas
	}
	return "ok", "" // idioma: no, lo leen programas
}

func unknown(key, name string) hallazgo {
	h := hallazgo{Senal: Senal{Clave: key, Nombre: name, Estado: SinDato}}
	h.dice(fija(textos.OrgGSaludSinComprobar))
	return h
}

// queue mira que la cola esté arrancada, que no haya trabajos esperando demasiado y que las pasadas periódicas de los agentes
// terminen (jobs.PlazoPeriodico). Las entregas de webhooks se atascan por culpa de quien las recibe.
func (v *Vigia) queue(ctx context.Context, now time.Time) (hallazgo, error) {
	h := hallazgo{Senal: Senal{Clave: Cola, Nombre: "Cola de trabajos", Estado: Bien}, // idioma: no (NombreIn lo traduce)
		grace: shortGrace, again: againOutage, subject: fija(textos.OrgGSaludColaAsunto)}
	h.dice(fija(textos.OrgGSaludColaBien))
	remedy := fija(textos.OrgGSaludColaRemedio)
	if v.ColaViva != nil && !v.ColaViva() {
		h.Estado = Mal
		h.dice(fija(textos.OrgGSaludColaParada))
		h.arregla(fija(textos.OrgGSaludColaParadaRemedio))
		return h, nil
	}
	var n int64
	if err := v.Pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE state = 'available' AND queue <> $1 AND scheduled_at < $2`,
		jobs.QueueWebhooks, now.Add(-queueStuck)).Scan(&n); err != nil {
		return h, err
	}
	if n > 0 {
		h.Estado = Mal
		h.arregla(remedy)
		h.dice(func(ctx context.Context) string {
			return textos.OrgGSaludColaEsperando.T(ctx, int(queueStuck.Minutes()), n)
		})
		return h, nil
	}
	stopped, err := v.stoppedPeriodic(ctx, now)
	if err != nil {
		return h, err
	}
	if len(stopped) > 0 {
		h.Estado = Mal
		h.arregla(remedy)
		h.dice(con(textos.OrgGSaludColaPeriodicos, strings.Join(stopped, ", ")))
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
	h := hallazgo{Senal: Senal{Clave: c.Clave, Nombre: c.Nombre}, grace: longGrace}
	named := h.Senal
	h.subject = func(ctx context.Context) string {
		return textos.OrgGSaludCertAsunto.T(ctx, minuscula(named.NombreIn(ctx)))
	}
	setting := "JIGHUB_BASE_URL"
	switch c.Clave {
	case CertificadoJigd:
		setting = "JIGHUB_JIGD_PUBLIC_URL"
	case CertificadoSitios:
		setting = "JIGHUB_SITES_DOMAIN"
	}
	step := con(textos.OrgGSaludCertRemedio, setting)
	broken, expiring := juntas(fija(textos.OrgGSaludCertAfecta), step), juntas(fija(textos.OrgGSaludCertAunNo), step)
	until, err := c.Vence(ctx)
	switch {
	case errors.Is(err, ErrCertificado):
		h.Estado = Mal
		h.dice(fija(textos.OrgGSaludCertOtroNombre))
		h.arregla(broken)
	case err != nil:
		h.Estado = SinDato
		h.dice(fija(textos.OrgGSaludCertNoLlega))
	case until.Before(now):
		h.Estado = Mal
		h.dice(con(textos.OrgGSaludCertVencio, until.UTC().Format("2006-01-02")))
		h.arregla(broken)
	case until.Sub(now) < certWarn:
		h.Estado = Mal
		h.arregla(expiring)
		h.dice(con(textos.OrgGSaludCertQuedan, int(until.Sub(now).Hours()/24)))
	default:
		h.Estado = Bien
		h.dice(con(textos.OrgGSaludCertVale, until.UTC().Format("2006-01-02")))
	}
	return h
}

func (v *Vigia) backupLate(ctx context.Context, now time.Time, b Respaldo, record bool) (hallazgo, error) {
	al := hallazgo{Senal: Senal{Clave: RespaldoAtrasado, Nombre: "Respaldo", Estado: Bien}, subject: fija(textos.OrgGSaludRespaldoAsunto)} // idioma: no (NombreIn lo traduce)
	remedy := fija(textos.OrgGSaludRespaldoRemedio)
	if !b.Last.IsZero() {
		when := b.Last.UTC().Format("2006-01-02 15:04")
		al.dice(con(textos.OrgGSaludRespaldoUltimo, when))
		if b.Late {
			al.Estado = Mal
			al.arregla(remedy)
			al.body = con(textos.OrgGSaludRespaldoUltimoCuerpo, when)
		}
		if record {
			if _, err := v.Pool.Exec(ctx, `DELETE FROM instance_settings WHERE key = $1`, backupNever); err != nil {
				return al, err
			}
		}
		return al, nil
	}
	al.Estado = Mal
	al.dice(fija(textos.OrgGSaludRespaldoNinguno))
	al.arregla(remedy)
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
	var what []frase
	steps := []frase{fija(textos.OrgGSaludFallidoRemedio)}
	if b.Failed {
		what = append(what, fija(textos.OrgGSaludIntentoMal))
		steps = append(steps, fija(textos.OrgGSaludFallidoIntento))
	}
	if b.RestoreFailed {
		what = append(what, fija(textos.OrgGSaludRestauracionMal))
		steps = append(steps, fija(textos.OrgGSaludFallidoEnsayo))
	}
	if b.OffsiteFailed {
		what = append(what, fija(textos.OrgGSaludCopiaFueraMal))
		steps = append(steps, fija(textos.OrgGSaludFallidoFuera))
	}
	h := hallazgo{Senal: Senal{Clave: RespaldoFallido, Nombre: "Último respaldo y restauración", Estado: Bien}, // idioma: no (NombreIn lo traduce)
		subject: fija(textos.OrgGSaludFallidoAsunto)}
	h.dice(fija(textos.OrgGSaludSinFallos))
	if len(what) > 0 {
		h.Estado = Mal
		h.dice(juntas(what...))
		h.arregla(juntas(append(steps, fija(textos.OrgGSaludFallidoSolo))...))
	}
	return h
}

// backupRoom avisa antes de que un respaldo deje de caber.
func backupRoom(b Respaldo) hallazgo {
	h := hallazgo{Senal: Senal{Clave: RespaldoSitio, Nombre: "Sitio para respaldos", Estado: Bien}, // idioma: no (NombreIn lo traduce)
		subject: fija(textos.OrgGSaludSitioAsunto)}
	h.dice(fija(textos.OrgGSaludHaySitio))
	if b.Room != "" {
		h.Estado = Mal
		h.dice(con(textos.OrgGSaludSitioDice, b.Room))
		h.arregla(fija(textos.OrgGSaludSitioRemedio))
	}
	return h
}

// setAside cuenta los cambios que el índice apartó en el último día (index.SetAside). El proyecto y el @N están en el registro.
func (v *Vigia) setAside(ctx context.Context, now time.Time) (hallazgo, error) {
	al := hallazgo{Senal: Senal{Clave: Indice, Nombre: "Índice del código", Estado: Bien}, // idioma: no (NombreIn lo traduce)
		subject: fija(textos.OrgGSaludIndiceAsunto)}
	al.dice(fija(textos.OrgGSaludIndiceBien))
	var n int64
	if err := v.Pool.QueryRow(ctx, `SELECT count(*) FROM instance_settings WHERE starts_with(key, $1) AND updated_at > $2`,
		index.PrefijoApartado, now.Add(-24*time.Hour)).Scan(&n); err != nil {
		return al, err
	}
	if n > 0 {
		al.Estado = Mal
		al.arregla(fija(textos.OrgGSaludIndiceRemedio))
		al.dice(con(textos.OrgGSaludIndiceMal, n))
		al.body = func(ctx context.Context) string {
			return textos.OrgGSaludIndiceResto.T(ctx, textos.OrgGSaludIndiceMal.T(ctx, n))
		}
	}
	return al, nil
}

// osvGrace deja pasar el reintento de la hora siguiente antes de escribir a nadie: el panel lo dice desde el primer fallo.
const osvGrace = 2 * time.Hour

// vulnerabilities dice qué ecosistemas de la base de OSV no se pudieron actualizar y por qué, juntando los del mismo motivo.
func vulnerabilities(broken []osv.Failure) hallazgo {
	h := hallazgo{Senal: Senal{Clave: Vulnerabilidades, Nombre: "Base de vulnerabilidades", Estado: Bien}, // idioma: no (NombreIn lo traduce)
		grace: osvGrace, subject: fija(textos.OrgGSaludVulnsAsunto)}
	h.dice(fija(textos.OrgGSaludVulnsBien))
	if len(broken) == 0 {
		return h
	}
	var causes []string
	names := map[string][]string{}
	var last time.Time
	for _, f := range broken {
		if _, ok := names[f.Error]; !ok {
			causes = append(causes, f.Error)
		}
		names[f.Error] = append(names[f.Error], f.Ecosystem)
		if f.At.After(last) {
			last = f.At
		}
	}
	for i, cause := range causes {
		causes[i] = strings.Join(names[cause], ", ") + ": " + cause
	}
	when, what := last.UTC().Format("2006-01-02 15:04"), strings.Join(causes, "; ")
	h.Estado = Mal
	h.dice(func(ctx context.Context) string { return textos.OrgGSaludVulnsMal.T(ctx, when, what) })
	h.arregla(fija(textos.OrgGSaludVulnsRemedio))
	return h
}

// discarded cuenta por tipo lo descartado en el último día. Las entregas de webhooks fallan por culpa de quien las recibe. No
// lleva argumentos ni errores: pueden nombrar a personas.
func (v *Vigia) discarded(ctx context.Context, now time.Time) (hallazgo, error) {
	al := hallazgo{Senal: Senal{Clave: Trabajos, Nombre: "Trabajos descartados", Estado: Bien}, // idioma: no (NombreIn lo traduce)
		subject: fija(textos.OrgGSaludDescartadosAsunto)}
	al.dice(fija(textos.OrgGSaludDescartadosBien))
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
		al.Estado = Mal
		al.arregla(fija(textos.OrgGSaludDescartadosRemedio))
		al.dice(con(textos.OrgGSaludDescartadosMal, total))
		al.body = con(textos.OrgGSaludDescartadosCuerpo, strings.TrimRight(lines.String(), "\n"))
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
			failed = append(failed, fmt.Errorf("latido: %w", err)) // idioma: no (error interno y registro)
		}
	}
	if v.since == nil {
		v.since = map[string]time.Time{}
	}
	v.open = nil
	if len(found) > 1 { // con la base en pie
		if prefs, err := LeerPreferencias(ctx, v.Pool); err != nil {
			failed = append(failed, fmt.Errorf("leer los avisos elegidos: %w", err)) // idioma: no (error interno y registro)
		} else {
			v.prefs = prefs
		}
		if idiomas, err := v.idiomasDeAdmins(ctx); err == nil {
			v.idiomas = idiomas
		} else {
			slog.WarnContext(ctx, "salud: no se pudo leer el idioma de quien administra", "error", err) // idioma: no (registro)
		}
		if v.open, err = v.openAlerts(ctx); err != nil {
			failed = append(failed, fmt.Errorf("leer los avisos abiertos: %w", err)) // idioma: no (error interno y registro)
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
				_, err := v.send(ctx, h, to, v.recovered(h))
				failed = append(failed, err)
			}
			continue
		}
		if err := v.tell(ctx, now, h, open); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", h.Clave, err)) // idioma: no (error interno y registro)
		}
	}
	if v.Mail != nil && (len(found) > 1) { // con la base en pie
		// Si una lectura falla se conserva la lista anterior, que es la que se usará con la base caída.
		if admins, err := v.Q.ListInstanceAdminMails(ctx); err != nil {
			failed = append(failed, fmt.Errorf("leer quién administra: %w", err)) // idioma: no (error interno y registro)
		} else {
			v.admins = admins
		}
		if ids := v.prefs[Base].Para; len(ids) == 0 {
			v.baseTo = nil
		} else if mails, err := correosDe(ctx, v.Pool, ids); err != nil {
			failed = append(failed, fmt.Errorf("leer a quién avisar de la base: %w", err)) // idioma: no (error interno y registro)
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

// correo es el asunto y el cuerpo de un aviso en el idioma de ctx.
type correo func(ctx context.Context) (subject, body string)

func minuscula(s string) string { return strings.ToLower(s[:1]) + s[1:] }

// idiomasDeAdmins es el idioma que eligió cada persona que administra, por su correo.
func (v *Vigia) idiomasDeAdmins(ctx context.Context) (map[string]string, error) {
	rows, err := v.Pool.Query(ctx, `SELECT COALESCE(NULLIF(u.email, ''), p.email, '')::text, u.language FROM users u
		LEFT JOIN notification_prefs p ON p.user_id = u.id WHERE u.is_instance_admin AND u.disabled_at IS NULL`)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var mail, lang string
	_, err = pgx.ForEachRow(rows, []any{&mail, &lang}, func() error {
		out[strings.ToLower(mail)] = lang
		return nil
	})
	return out, err
}

func (v *Vigia) recovered(h hallazgo) correo {
	return func(ctx context.Context) (string, string) {
		subject := textos.OrgGSaludVuelveAsunto.T(ctx, minuscula(h.NombreIn(ctx)), v.host())
		return subject, h.DetalleIn(ctx) + "\n\n" + textos.OrgGSaludComoVa.T(ctx, v.BaseURL+"/admin") + "\n"
	}
}

// message arma el asunto y el cuerpo de un aviso.
func (v *Vigia) message(h hallazgo) correo {
	return func(ctx context.Context) (string, string) {
		body := h.DetalleIn(ctx)
		if h.body != nil {
			body = h.body(ctx)
		}
		if h.Remedio != "" {
			body += "\n\n" + h.RemedioIn(ctx)
		}
		body += "\n\n" + textos.OrgGSaludComoVa.T(ctx, v.BaseURL+"/admin") + "\n" + textos.OrgGSaludSeRepite.T(ctx) + "\n"
		return textos.OrgGSaludAsunto.T(ctx, h.subject(ctx), v.host()), body
	}
}

// tellDatabase avisa de que la base no responde. Sin ella no hay dónde anotar el turno ni el cupo del correo: se recuerda en
// memoria y, si el correo no sale, queda el webhook.
func (v *Vigia) tellDatabase(ctx context.Context, now time.Time, h hallazgo, to []string) error {
	if !v.dbAlerted.IsZero() && now.Sub(v.dbAlerted) < 24*time.Hour {
		return nil
	}
	sent, err := v.send(ctx, h, to, v.message(h))
	if sent {
		v.dbAlerted = now
		return nil
	}
	return err
}

// send manda por los canales que haya. sent: salió por alguno. err: algo falló y tiene sentido repetirlo.
func (v *Vigia) send(ctx context.Context, h hallazgo, admins []string, say correo) (sent bool, failed error) {
	if v.Webhook != nil && !h.noWebhook {
		subject, body := say(enEspanol()) // lo recibe un programa
		if err := v.Webhook(ctx, h.Clave, subject, body); err != nil {
			failed = fmt.Errorf("webhook de avisos: %w", err) // idioma: no (error interno y registro)
		} else {
			sent = true
		}
	}
	if v.Mail == nil || h.noMail {
		return sent, failed
	}
	written := func(to string) (string, string) { return say(idioma.Con(ctx, v.idiomas[strings.ToLower(to)])) }
	deliver := func(to string) error {
		subject, body := written(to)
		return v.Mail.Deliver(ctx, notify.ClassSecurity, to, subject, body)
	}
	// Con la base caída no hay cupo ni supresiones que consultar.
	if direct, ok := v.Mail.(carteroDirecto); ok && h.Clave == Base && h.Estado == Mal {
		deliver = func(to string) error {
			subject, body := written(to)
			return direct.DeliverWithoutDatabase(to, subject, body)
		}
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
	sent, failed := v.send(ctx, h, admins, v.message(h))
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
	sent, failed := v.send(ctx, h, admins, v.recovered(h))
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
			slog.WarnContext(ctx, "avisos a la administración: no se pudieron revisar", "error", err) // idioma: no (error interno y registro)
		}
		cancel()
	}
}
