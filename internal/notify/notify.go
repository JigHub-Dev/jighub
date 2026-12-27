// Package notify es el modelo de eventos y notificaciones de jighub: qué hechos se registran, a quién le avisan y cómo se
// agrupan. Es por excepción (docs/diseno/COMUNIDAD.md §8): una persona recibe menciones, aprobaciones de zona pendientes,
// incidentes, reversiones de lo suyo y reparos de revisión; los lands de agentes solo llegan como un resumen por tarea y
// solo a quien se suscribió a «todo».
//
// Cómo lo usan los demás módulos:
//
//	hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindMention, Targets: []uuid.UUID{u.ID}, Title: "…", Href: "…", Key: "mencion:<id>"})
//
// `Key` hace idempotente el evento: publicar dos veces lo mismo no avisa dos veces. Quien publica no decide el destinatario
// (salvo en las menciones, donde ya lo sabe): lo decide la política de este paquete con la `Directory` de la instalación.
package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/antes"
	"jighub/internal/autoria"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Kind es el tipo de un evento.
type Kind string

const (
	// KindMention: alguien (persona o agente) fue mencionado. Va a esa persona, inmediata.
	KindMention Kind = "mencion"
	// KindApproval: un land quedó pendiente de aprobación en una zona protegida (A3). Va a quienes pueden aprobar.
	KindApproval Kind = "aprobacion"
	// KindDecision: una persona aprobó o rechazó una aprobación de zona (A3) que ya no está pendiente (o, si se aprobó, entró o se
	// bloqueó). Va a quien responde por el agente autor y a quien la pidió si se conoce (`Data["human"]`), más `Targets`; nunca a quien
	// decidió (`Except`). Cierra el aviso de pendiente del mismo asunto.
	KindDecision Kind = "decision"
	// KindIncident: el verificador abrió un incidente. Una sola vez por incidente.
	KindIncident Kind = "incidente"
	// KindIncidentClosed: el incidente se cerró (vuelve el verde). Cierra los avisos del incidente; no avisa a nadie.
	KindIncidentClosed Kind = "incidente-cerrado"
	// KindRevert: el servidor revirtió un cambio. Va a quien responde por el agente autor.
	KindRevert Kind = "reversion"
	// KindRepair: jig pide reparar un choque o una rotura (P16). Va a quien responde por el agente autor; sustituye al aviso de
	// la reversión del mismo cambio.
	KindRepair Kind = "reparacion"
	// KindConcern: una nota de revisión con reparos (`review-concern`) abierta sobre un cambio. Va a quien responde por su autor.
	KindConcern Kind = "reparo"
	// KindProposal: una propuesta espera a quien la una (abierta, actualizada) o tuvo respuesta (unida, cerrada). Va a `Targets` si los
	// hay (la autora, tras unirla) y si no a quienes aprueban en el proyecto.
	KindProposal Kind = "propuesta"
	// KindStalled: una carpeta ocupada lleva más de StalledAfter sin foto: el agente parece parado. Va a quien responde por el
	// agente (si no se sabe, a quienes administran). Una sola vez por parada; se cierra cuando vuelve la actividad o se libera la carpeta.
	KindStalled Kind = "parado"
	// KindStuck: la cola de land se atascó: el lote en curso lleva más de StuckAfter uniéndose o compilando, o un land espera ese
	// tiempo su turno. Va a quienes administran y a quien responde por los agentes afectados (`Data["agents"]`, o `Actor`). Una sola
	// vez por lote o por espera; se cierra cuando el lote termina o el land sale de la espera.
	KindStuck Kind = "atascado"
	// KindStall: el enjambre de un proyecto se atasca (internal/atasco): no entra nada, el tronco sigue en rojo, se revierte
	// demasiado, un archivo o un issue falla una y otra vez o una tarea no encuentra máquina. Va a quienes administran y a quien responde por los agentes
	// nombrados (`Data["agents"]`). Una sola vez por episodio.
	KindStall Kind = "enjambre-atascado"
	// KindStallOver: ese episodio pasó. Cierra su aviso y sale por webhook; no avisa a nadie.
	KindStallOver Kind = "enjambre-destrabado"
	// KindReport, KindAppeal: llegó un reporte o una apelación a la cola de moderación de un proyecto. Van a `Targets` (quien lo modera),
	// inmediatas y una vez por reporte o apelación; se cierran cuando alguien las resuelve (moderación avanzada).
	KindReport Kind = "reporte"
	KindAppeal Kind = "apelacion"
	// KindSanction, KindAppealResult: la persona sancionada lee la nota que le dejaron y, después, la respuesta a su apelación.
	KindSanction     Kind = "sancion"
	KindAppealResult Kind = "apelacion-resuelta"
	// KindTakedown, KindTakedownResult, KindReportReviewed: se ocultó o retiró algo tuyo, qué pasó con tu apelación y que se
	// revisó un reporte tuyo. Los escriben en la bandeja los disparadores de la migración 20261236700000, sin correo.
	KindTakedown       Kind = "retirada"
	KindTakedownResult Kind = "retirada-resuelta"
	KindReportReviewed Kind = "reporte-revisado"
	// KindOrgBlock: la organización bloqueó a una persona en todos sus proyectos; lee el motivo. Va solo a `Targets`, sin proyecto.
	KindOrgBlock Kind = "bloqueo-org"
	// KindIssueOpened: se abrió un issue. Sale por webhook y llega a quien mantiene: en un resumen del día o, si lleva la etiqueta
	// de seguridad (`Data["urgent"]`), al momento (issues_nuevas.go).
	KindIssueOpened Kind = "issue-abierto"
	// KindDependency: hay un fallo crítico o alto nuevo en una dependencia. Va solo a `Targets` (quien mantiene), agrupado.
	KindDependency Kind = "dependencia"
	// KindDeployment: un despliegue espera visto bueno o una vuelta atrás espera a quien la aplique (van a quienes aprueban), o
	// se aprobó, rechazó o falló el que alguien pidió (va a `Targets`).
	KindDeployment Kind = "despliegue"
	// KindTaskHold: una tarea en runners espera aprobación (a quien administra) o se decidió (a quien la pidió). Va a `Targets`
	// (internal/web/avisos_tareas.go).
	KindTaskHold Kind = "tarea-espera"
	// KindTaskFailed: una ejecución de una tarea falló, caducó o perdió su máquina. Va a `Targets`: quien la lanzó (o quien
	// responde por el agente); si salió sola, quien la aceptó, una vez por racha.
	KindTaskFailed Kind = "tarea-fallo"
	// KindAccess: alguien le dio a una persona acceso a un proyecto o a una organización. Va solo a `Targets`.
	KindAccess Kind = "acceso"
	// KindLand: un land de un agente entró. Nunca avisa solo: se acumula en un resumen por tarea.
	KindLand Kind = "land"
	// KindHistory: alguien subió historia de git (`jig git upload`). Uno por subida, traiga las confirmaciones que traiga
	// (internal/live/historia.go). Va a quien administra el proyecto y a quien pidió verlo todo.
	KindHistory Kind = "historia"
	// KindStorage: un dueño se acerca a su tope de espacio. No es de ningún proyecto; lo escribe internal/espacio.
	KindStorage Kind = "espacio"
	// KindFollowDigest: el resumen semanal de lo que hicieron las cuentas que una persona sigue (COMUNIDAD §8). Va solo a
	// `Targets`, una vez por semana, y solo si hubo algo que contar. Una estrella o un seguidor nuevo no tienen tipo: no avisan.
	KindFollowDigest Kind = "digest-seguidos"
	// KindDayDigest: el correo de «Hoy», solo para quien lo encendió (hoy.go). Va a `Targets`, una vez al día o a la semana.
	KindDayDigest Kind = "resumen-dia"
	// KindFilter: entraron issues en un filtro guardado con aviso (internal/jobs/filtros.go). Va solo a `Targets`, con el nombre del
	// filtro y los números, sin títulos; a nadie más se le anuncia.
	KindFilter Kind = "filtro"
	// KindDue: un issue abierto está por vencer o acaba de hacerlo (internal/jobs/fecha_limite.go). Va solo a `Targets`: quienes lo
	// tienen asignado o, si no hay ninguno, quien lo abrió.
	KindDue Kind = "vence"
	// KindQuestion: un agente pregunta y espera respuesta. No es un evento (ni webhook ni actividad, que ve más gente que los
	// miembros): el aviso lo escribe internal/issues para quien responde por el agente y se cierra al responder, retirar o caducar.
	KindQuestion Kind = "pregunta"
	// KindQueue: un issue de la cola de agentes volvió sin terminarse o agotó sus intentos. Como KindQuestion, no es un evento (la
	// cola la ven los miembros): lo escribe internal/issues para quien mantiene y quien lo puso, sin repetir avisos abiertos.
	KindQueue Kind = "cola-agentes"
	// KindClaim: alguien apartó una tarea para empezar (internal/community/apartar.go). No es un evento: un solo aviso abierto
	// por persona y proyecto para quien mantiene, en los resúmenes.
	KindClaim Kind = "apartada"
	// KindAgentLimit: un agente quedó parado por un tope (internal/topesagente). Sin proyecto; va solo a `Targets`, quien
	// responde por él.
	KindAgentLimit Kind = "tope-agente"
	// KindAgentStuck: un agente dice que está atascado. Como KindQueue, no es un evento (lo ven los miembros): lo escribe
	// internal/issues para quien responde por él, sin su línea (docs/diseno/AVANCE-DE-AGENTES.md).
	KindAgentStuck Kind = "agente-atascado"
	// KindBudget: un presupuesto de tokens está cerca del tope o frenó (internal/presupuesto). Sin proyecto; va solo a `Targets`,
	// quien mantiene el proyecto y, en el de un agente, quien responde por él.
	KindBudget Kind = "presupuesto"
	// KindRecurringOff: se apagó un issue que se repite porque quien lo puso ya no puede abrirlo. No es un evento: lo escribe
	// internal/automations para quien mantiene el proyecto, una vez.
	KindRecurringOff Kind = "repeticion"
	// KindRuleOff: se apagó sola una automatización. Como KindRecurringOff: lo escribe internal/automations, una vez.
	KindRuleOff Kind = "regla"
	// KindExpiry: una credencial va a caducar o acaba de hacerlo (internal/caducidad). Sin proyecto; va solo a `Targets`, quien
	// la administra.
	KindExpiry Kind = "caducidad"
	// KindVisibility: cambió quién puede ver un proyecto o su sitio. No es un evento: lo escribe internal/hechos
	// para quienes lo administran.
	KindVisibility Kind = "visibilidad"
	// KindDigest es el tipo de la notificación agrupada (no es un evento).
	KindDigest Kind = "resumen-tarea"
)

// StalledAfter es el tiempo sin foto tras el cual una carpeta ocupada avisa de que su agente está parado.
const StalledAfter = 2 * time.Hour

// StuckAfter es el tiempo que puede llevar un lote en curso, o un land esperando su turno, antes de avisar de que la cola está atascada.
const StuckAfter = 10 * time.Minute

// MailKinds son los tipos de aviso inmediato de los que cada persona puede apagar el correo, en el orden de sus ajustes.
var MailKinds = []Kind{KindQuestion, KindApproval, KindIncident, KindRevert, KindRepair, KindStalled, KindStuck, KindStall, KindProposal, KindAppRequest, KindDeployment, KindTaskHold, KindTaskFailed, KindQueue, KindAgentLimit, KindAgentStuck, KindBudget, KindHistory, KindVisibility, KindHeld, KindRecurringOff, KindRuleOff}

// Urgency dice cómo se entrega.
type Urgency string

const (
	Immediate Urgency = "inmediata"
	Summary   Urgency = "resumen"
)

// Level es la suscripción de una persona a un proyecto.
type Level string

const (
	LevelExceptions Level = "excepciones"
	LevelAll        Level = "todo"
	LevelSilent     Level = "silencio"
)

// Event es un hecho que jighub registra y del que puede avisar.
type Event struct {
	Project store.Project
	OrgSlug string // para armar el enlace; vacío usa Href tal cual
	Kind    Kind
	Tx      uint64
	Actor   string // agente o persona que lo causó
	Task    string
	Subject string // A3, N1, incidente 2: lo que identifica el asunto dentro del proyecto
	Title   string
	Body    string
	Href    string
	Data    map[string]any
	Key     string // clave de idempotencia; obligatoria
	// Targets son destinatarios explícitos (menciones). Para el resto la política decide.
	Targets []uuid.UUID
	// Except son personas a quienes no se avisa aunque la política las alcance (quien causó el evento).
	Except []uuid.UUID
	// Coalesce suma el aviso a uno abierto del mismo tipo y asunto de la última hora, en lugar de crear otro: un humano no
	// recibe más de un aviso por hilo y hora (COMUNIDAD §8).
	Coalesce bool
	// Resolves cierra los avisos abiertos de ese tipo y asunto (por ejemplo, el incidente cerrado cierra el aviso del incidente).
	Resolves Kind
	// Mail dice que el aviso es de algo dirigido a quien lo recibe (CatReply, CatReview, CatMerge): sale por correo salvo que
	// apague esa categoría. Vacío, es una excepción de operación y solo sale a quien encendió los inmediatos. Las menciones,
	// decisiones y reparos ya se sabe cuáles son.
	Mail string
	// Wordings es el texto del aviso en cada idioma, cuando va a varias personas: a cada una le llega el suyo. Title y Body son
	// los del evento (actividad y webhooks) y lo que queda si falta el idioma de alguien.
	Wordings map[idioma.Lengua]Wording
}

// Wording es un aviso dicho en un idioma; vacío, se queda lo del evento.
type Wording struct {
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
}

// Directory responde las preguntas de «quién» que dependen de las cuentas de la instalación. La implementación por
// defecto (OrgDirectory) usa los miembros de la organización; cuando existan agentes con responsable (P13) y `Can()`,
// se sustituye sin tocar la política.
type Directory interface {
	// Members son las personas del proyecto.
	Members(ctx context.Context, p store.Project) ([]uuid.UUID, error)
	// Approvers son las personas que pueden aprobar zonas protegidas del proyecto (humanos autenticados).
	Approvers(ctx context.Context, p store.Project) ([]uuid.UUID, error)
	// Responsible son las personas que responden por un agente; vacío si no se sabe.
	Responsible(ctx context.Context, p store.Project, agent, human string) ([]uuid.UUID, error)
}

// Sink recibe cada evento nuevo ya guardado: la capa en vivo (SSE, o el sondeo de hoy) se engancha aquí.
type Sink interface {
	Emit(ctx context.Context, ev store.Event)
}

// Sinks reparte cada evento a varios Sink (la capa en vivo y los webhooks).
type Sinks []Sink

// Emit implementa Sink.
func (ss Sinks) Emit(ctx context.Context, ev store.Event) {
	for _, s := range ss {
		s.Emit(ctx, ev)
	}
}

// Hub registra eventos y reparte notificaciones.
type Hub struct {
	q    store.Querier
	dir  Directory
	sink Sink // webhooks (o, en las pruebas, la capa en vivo)
	live Sink // señales en vivo de este proceso
	// pool y queue hacen durable el reparto (SetOutbox).
	pool  *pgxpool.Pool
	queue Queue
}

// New crea el Hub. dir puede ser nil (se usa OrgDirectory); sink puede ser nil.
func New(q store.Querier, dir Directory, sink Sink) *Hub {
	if dir == nil {
		dir = OrgDirectory{Q: q}
	}
	return &Hub{q: q, dir: dir, sink: sink}
}

// SetSink conecta los webhooks después de crear el Hub.
func (h *Hub) SetSink(s Sink) { h.sink = s }

// fanoutTimeout es lo más que dura guardar un evento y, sin cola, repartirlo.
const fanoutTimeout = 30 * time.Second

// Publish guarda el evento y el trabajo que reparte sus notificaciones (sin cola, las reparte en el acto). Devuelve false si ya
// existía (misma Key). Si ctx lleva una transacción (db.WithTx), todo entra con ella.
func (h *Hub) Publish(ctx context.Context, ev Event) (bool, error) {
	if ev.Key == "" {
		return false, fmt.Errorf("notify: el evento %q no trae Key", ev.Kind) // idioma: no (va al registro)
	}
	data := ev.Data
	if data == nil {
		data = map[string]any{}
	}
	if ev.Subject != "" {
		data["subject"] = ev.Subject
	}
	if ev.Mail != "" {
		data["correo"] = ev.Mail
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return false, err
	}
	var tx *int64
	if ev.Tx > 0 {
		v := int64(ev.Tx)
		tx = &v
	}
	var pid *uuid.UUID // un resumen de seguidos no es de un proyecto
	if ev.Project.ID != uuid.Nil {
		pid = &ev.Project.ID
	}
	params := store.InsertHubEventParams{
		ProjectID: pid, Kind: string(ev.Kind), Tx: tx, Actor: ev.Actor, Task: ev.Task, Subject: ev.Subject,
		Title: ev.Title, Body: ev.Body, Data: raw, DedupeKey: ev.Key,
	}
	// El hecho ya pasó: que se corte la petición o se apague el proceso no puede perder su aviso.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fanoutTimeout)
	defer cancel()
	if h.queue != nil {
		f := Fanout{ProjectID: ev.Project.ID, Security: ev.Kind == KindSecurity, Href: ev.Href, Targets: ev.Targets, Except: ev.Except,
			Coalesce: ev.Coalesce, Resolves: ev.Resolves, Wordings: ev.Wordings}
		row, fresh, nested, err := h.save(ctx, params, f)
		if err != nil || !fresh {
			return false, err
		}
		// Dentro de la transacción de otro aún no se ve nada: la señal sale al terminar el reparto.
		if h.live != nil && !nested {
			h.live.Emit(ctx, row)
		}
		return true, nil
	}
	row, err := h.q.InsertHubEvent(ctx, params)
	if err != nil {
		if isNoRows(err) {
			return false, nil // ya estaba
		}
		return false, err
	}
	if err := h.fanout(ctx, ev, row); err != nil {
		slog.Error("notify: no se pudo repartir el evento", "evento", row.ID, "error", err)
	}
	if h.live != nil {
		h.live.Emit(ctx, row)
	}
	return true, nil
}

// ResolveExcept cierra los avisos abiertos de un tipo cuyo asunto no está en `keep`: tras un reinicio, quien observa no recuerda
// cuáles abrió, y así lo que ya terminó mientras tanto no queda abierto.
func (h *Hub) ResolveExcept(ctx context.Context, p store.Project, kind Kind, keep []string) {
	pid := p.ID
	if keep == nil {
		keep = []string{}
	}
	err := h.q.SettleHubEventsExcept(ctx, store.SettleHubEventsExceptParams{ProjectID: pid, Kind: string(kind), Subjects: keep})
	if err == nil {
		err = h.q.ResolveNotificationsExcept(ctx, store.ResolveNotificationsExceptParams{ProjectID: &pid, Kind: string(kind), Subjects: keep})
	}
	if err != nil {
		slog.Warn("notify: no se pudieron cerrar los avisos", "tipo", kind, "error", err)
	}
}

// Resolve cierra los avisos abiertos de un asunto (la aprobación ya se decidió, el reparo se cerró, el incidente terminó).
func (h *Hub) Resolve(ctx context.Context, p store.Project, kind Kind, subject string) {
	if err := h.settle(ctx, p.ID, kind, subject, math.MaxInt64); err != nil {
		slog.Warn("notify: no se pudieron cerrar los avisos", "tipo", kind, "asunto", subject, "error", err)
	}
}

// Retitle reescribe el texto de los avisos abiertos de un asunto sin volver a avisar.
func (h *Hub) Retitle(ctx context.Context, p store.Project, kind Kind, subject, title, body string) {
	pid := p.ID
	if err := h.q.RetitleHubEvents(ctx, store.RetitleHubEventsParams{ProjectID: pid, Kind: string(kind), Subject: subject, Title: title, Body: body}); err != nil {
		slog.Warn("notify: no se pudo reescribir el evento", "tipo", kind, "asunto", subject, "error", err)
	}
	if err := h.q.RetitleNotifications(ctx, store.RetitleNotificationsParams{ProjectID: &pid, Kind: string(kind), Subject: subject, Title: title, Body: body}); err != nil {
		slog.Warn("notify: no se pudo reescribir el aviso", "tipo", kind, "asunto", subject, "error", err)
	}
}

// Delivery es una entrega decidida por la política: a quién y cómo.
type Delivery struct {
	User    uuid.UUID
	Urgency Urgency
	Group   string // no vacío: se acumula en un resumen
}

// Plan decide a quién avisa un evento. Es la política de COMUNIDAD §8, aislada para poder probarla sin base de datos
// (recibe ya resueltas las personas de cada rol).
func Plan(ev Event, who Who) []Delivery {
	seen := map[uuid.UUID]bool{}
	var out []Delivery
	add := func(u uuid.UUID, urg Urgency, group string) {
		if seen[u] {
			return
		}
		seen[u] = true
		out = append(out, Delivery{User: u, Urgency: urg, Group: group})
	}
	switch ev.Kind {
	case KindMention, KindReport, KindAppeal, KindSanction, KindAppealResult, KindOrgBlock, KindSecurity, KindAppRequest, KindAccess, KindDependency, KindFilter, KindLeak, KindExpiry, KindAgentLimit, KindBudget, KindTaskHold, KindTaskFailed, KindDue:
		for _, u := range ev.Targets {
			add(u, Immediate, "")
		}
	case KindApproval:
		for _, u := range who.Approvers {
			add(u, Immediate, "")
		}
	case KindFollowDigest:
		for _, u := range ev.Targets {
			add(u, Summary, "")
		}
	case KindDayDigest: // lo pidió aparte: no depende de la frecuencia de resúmenes
		for _, u := range ev.Targets {
			add(u, Immediate, "")
		}
	case KindIssueOpened:
		for _, u := range who.Approvers {
			if who.Level[u] == LevelSilent {
				continue
			}
			if ev.Data["urgent"] == true {
				add(u, Immediate, "")
				continue
			}
			day, _ := ev.Data["day"].(string)
			add(u, Summary, issueGroup(ev.Project.ID, day))
		}
	case KindDecision:
		for _, u := range ev.Targets {
			add(u, Immediate, "")
		}
		for _, u := range who.Responsible {
			add(u, Immediate, "")
		}
	case KindProposal, KindDeployment:
		targets := ev.Targets
		if len(targets) == 0 {
			targets = who.Approvers
		}
		for _, u := range targets {
			add(u, Immediate, "")
		}
	case KindIncident:
		for _, u := range who.Responsible {
			add(u, Immediate, "")
		}
		for _, u := range who.Members {
			if who.Level[u] == LevelSilent {
				continue
			}
			add(u, Immediate, "")
		}
	case KindStuck, KindStall:
		for _, u := range who.Approvers {
			add(u, Immediate, "")
		}
		for _, u := range who.Responsible {
			add(u, Immediate, "")
		}
	case KindRevert, KindRepair, KindConcern, KindStalled:
		if ev.Kind == KindRevert && ev.Data["repair"] == true {
			break // lo cuenta el aviso de reparación
		}
		targets := who.Responsible
		if len(targets) == 0 {
			targets = who.Approvers // sin responsable conocido, lo ve quien administra
		}
		for _, u := range targets {
			add(u, Immediate, "")
		}
		if ev.Kind == KindRevert || ev.Kind == KindRepair { // el reparo ya le llega por la conversación
			for _, u := range who.Author {
				add(u, Immediate, "")
			}
		}
	case KindHistory:
		for _, u := range who.Approvers {
			if who.Level[u] != LevelSilent && !who.Muted[u] {
				add(u, Immediate, "")
			}
		}
		for _, u := range who.Members {
			if who.Level[u] == LevelAll && !who.Muted[u] {
				add(u, Immediate, "")
			}
		}
	case KindLand:
		for _, u := range who.Members {
			if who.Level[u] == LevelAll && !who.Muted[u] {
				add(u, Summary, GroupKey(ev.Project.ID, ev.Task, ev.Actor))
			}
		}
	}
	return out
}

// Who reúne las personas de cada rol para un evento, ya resueltas.
type Who struct {
	Members     []uuid.UUID
	Approvers   []uuid.UUID
	Responsible []uuid.UUID
	// Author es la cuenta del agente que entró lo revertido o lo que hay que reparar, si tiene.
	Author []uuid.UUID
	Level  map[uuid.UUID]Level
	Muted  map[uuid.UUID]bool
}

// GroupKey es la clave del resumen por tarea: una fila abierta por (proyecto, tarea). Sin tarea, por agente.
func GroupKey(project uuid.UUID, task, actor string) string {
	k := strings.TrimSpace(task)
	if k == "" {
		k = "agente:" + actor
	}
	return "tarea:" + project.String() + ":" + k
}

func (h *Hub) deliver(ctx context.Context, ev Event, row store.Event) error {
	who, err := h.who(ctx, ev)
	if err != nil {
		return err
	}
	pid := row.ProjectID
	readers := NewReader(h.q)
	by, _ := ev.Data["by"].(string)
	actorOf, byOf := h.answersFor(ctx, ev.Project, ev.Actor), h.answersFor(ctx, ev.Project, by)
	// A quien dejó el reparo no se le avisa de su propio reparo, aunque responda por lo revisado.
	// `by` es su nombre de cuenta: no hace falta que lo haya vinculado como nombre de jig. Si no se sabe quién es, se avisa.
	var suyo uuid.UUID
	if ev.Kind == KindConcern && by != "" {
		if u, err := h.q.GetUserByHandleLower(ctx, by); err == nil {
			suyo = u.ID
		}
	}
	// El fallo de una persona no deja sin aviso a las demás; a quien falte se le deja al repetir.
	var failed []error
	for _, d := range Plan(ev, who) {
		if containsID(ev.Except, d.User) || d.User == suyo {
			continue
		}
		// Venga de Targets o de un rol, el aviso de un proyecto solo llega a quien lo lee ahora.
		if pid != nil && !AboutAccount(ev.Kind) {
			if ok, err := readers.UserSees(ctx, d.User, string(ev.Kind), *pid); err != nil {
				failed = append(failed, fmt.Errorf("permiso de %s: %w", d.User, err)) // idioma: no (va al registro)
				continue
			} else if !ok {
				continue
			}
		}
		if ev.Kind != KindMention && ev.Kind != KindApproval && ev.Actor != "" {
			if h.muted(ctx, d.User, ev.Actor, actorOf) {
				continue
			}
		}
		// En un reparo el actor es el autor del cambio; quien lo dejó también se puede silenciar.
		if ev.Kind == KindConcern && by != "" {
			if h.muted(ctx, d.User, by, byOf) {
				continue
			}
		}
		if err := h.deliverOne(ctx, d, ev, row); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// deliverOne deja el aviso de una persona y su marca, juntos.
func (h *Hub) deliverOne(ctx context.Context, d Delivery, ev Event, row store.Event) error {
	return h.atomically(ctx, func(ctx context.Context, q store.Querier) error {
		if h.pool != nil {
			// En este orden: primero la persona, después el evento.
			if err := q.LockNotices(ctx, d.User.String()); err != nil {
				return err
			}
			if _, err := q.LockHubEvent(ctx, row.ID); isNoRows(err) {
				return nil
			} else if err != nil {
				return err
			}
		}
		if n, err := q.MarkHubEvent(ctx, store.MarkHubEventParams{EventID: row.ID, Mark: d.User.String()}); err != nil || n == 0 {
			return err
		}
		if settled, err := q.HubEventMarked(ctx, store.HubEventMarkedParams{EventID: row.ID, Mark: markSettled}); err != nil || settled {
			return err
		}
		return h.write(ctx, q, d, ev, row)
	})
}

func (h *Hub) write(ctx context.Context, q store.Querier, d Delivery, ev Event, row store.Event) error {
	if len(ev.Wordings) > 0 {
		w := ev.Wordings[idioma.Actual(conIdiomaDe(ctx, q, d.User))]
		if w.Title != "" {
			ev.Title = w.Title
		}
		if w.Body != "" {
			ev.Body = w.Body
		}
	}
	pid := row.ProjectID
	var txp *int64
	if ev.Tx > 0 {
		v := int64(ev.Tx)
		txp = &v
	}
	if d.Group != "" && ev.Kind == KindIssueOpened {
		return h.upsertIssueDigest(ctx, q, d, ev, row)
	}
	if d.Group != "" {
		return h.upsertDigest(ctx, q, d, ev, row, txp)
	}
	// Un reparo, una fila: si ya está en la conversación no se repite como aviso.
	if by, _ := ev.Data["by"].(string); ev.Kind == KindConcern && by != "" && pid != nil && ev.Tx > 0 {
		if has, err := q.HasReviewNotice(ctx, store.HasReviewNoticeParams{UserID: d.User, ProjectID: *pid, Tx: strconv.FormatUint(ev.Tx, 10), Author: by}); err != nil || has {
			return err
		}
	}
	if ev.Coalesce && ev.Subject != "" {
		if _, err := q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{
			UserID: d.User, ProjectID: pid, Kind: string(ev.Kind), Subject: ev.Subject, EventID: &row.ID, Title: ev.Title, Body: ev.Body, Href: ev.Href, Detail: row.Data,
		}); !isNoRows(err) {
			return err
		}
	}
	_, err := q.InsertNotification(ctx, store.InsertNotificationParams{
		UserID: d.User, ProjectID: pid, EventID: &row.ID, Kind: string(ev.Kind), Urgency: string(d.Urgency), Subject: ev.Subject,
		Title: ev.Title, Body: ev.Body, Href: ev.Href, Tx: txp, Detail: row.Data,
	})
	return err
}

// Detail del resumen por tarea.
type Digest struct {
	Lands      int      `json:"lands"`
	Verdes     int      `json:"verdes"`
	Revertidos int      `json:"revertidos"`
	Agents     []string `json:"agentes"`
	First      uint64   `json:"desde"`
	Last       uint64   `json:"hasta"`
	Task       string   `json:"tarea"`
	// RevertedTx son los lands cuya reversión ya cuenta Revertidos.
	RevertedTx []uint64 `json:"revertidos_tx,omitempty"`
	// Antes y AntesRevertidos son lo que el resumen ya contó en un correo (o llevaba al actualizar a la versión que lo envía):
	// el correo siguiente no lo cuenta.
	Antes           int `json:"antes,omitempty"`
	AntesRevertidos int `json:"antes_revertidos,omitempty"`
}

func (h *Hub) upsertDigest(ctx context.Context, q store.Querier, d Delivery, ev Event, row store.Event, tx *int64) error {
	pid := ev.Project.ID
	cur := Digest{Task: ev.Task}
	switch old, err := q.GetOpenDigest(ctx, store.GetOpenDigestParams{UserID: d.User, GroupKey: d.Group}); {
	case err == nil:
		_ = json.Unmarshal(old.Detail, &cur)
	case !isNoRows(err):
		return err // sin saber lo que llevaba no se reescribe: se perdería la cuenta
	}
	cur.Lands++
	if ev.Actor != "" && !contains(cur.Agents, ev.Actor) {
		cur.Agents = append(cur.Agents, ev.Actor)
	}
	if cur.First == 0 || (ev.Tx > 0 && ev.Tx < cur.First) {
		cur.First = ev.Tx
	}
	if ev.Tx > cur.Last {
		cur.Last = ev.Tx
	}
	// La reversión pudo publicarse antes de que este land llegara a su resumen.
	if ev.Tx > 0 {
		reverted, err := q.LandRevertedPublished(ctx, store.LandRevertedPublishedParams{ProjectID: pid, Tx: strconv.FormatUint(ev.Tx, 10)})
		if err != nil {
			return err
		}
		if reverted {
			cur.revert(ev.Tx)
		}
	}
	raw, _ := json.Marshal(cur)
	title := DigestTitle(conIdiomaDe(ctx, q, d.User), cur)
	_, err := q.UpsertDigest(ctx, store.UpsertDigestParams{
		UserID: d.User, ProjectID: &pid, EventID: &row.ID, GroupKey: d.Group, Title: title, Body: ev.Body, Href: ev.Href, Tx: tx, Detail: raw,
	})
	return err
}

// revert suma al resumen la reversión del land tx; false si ya la contaba.
func (d *Digest) revert(tx uint64) bool {
	if slices.Contains(d.RevertedTx, tx) {
		return false
	}
	d.RevertedTx = append(d.RevertedTx, tx)
	d.Revertidos++
	return true
}

// countReverted suma la reversión de un land de principal a los resúmenes abiertos de su tarea, de los mismos que los reciben
// (miembros y observadores). El reparto del land hace lo propio si le toca después (upsertDigest).
func (h *Hub) countReverted(ctx context.Context, ev Event) error {
	var tx uint64
	switch n := ev.Data["revierte"].(type) {
	case uint64: // sin cola
		tx = n
	case float64: // leído de la fila
		tx = uint64(n)
	}
	// Los resúmenes solo cuentan lands del principal.
	if _, other := ev.Data["trunk"]; other || tx == 0 {
		return nil
	}
	rec, err := h.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: ev.Project.ID, Tx: int64(tx)})
	if isNoRows(err) {
		return nil
	} else if err != nil {
		return err
	}
	who, err := h.who(ctx, Event{Project: ev.Project, Kind: KindLand})
	if err != nil {
		return err
	}
	pid, key := ev.Project.ID, GroupKey(ev.Project.ID, rec.Task, rec.Agent)
	var failed []error
	for _, u := range who.Members {
		failed = append(failed, h.atomically(ctx, func(ctx context.Context, q store.Querier) error {
			if h.pool != nil {
				if err := q.LockNotices(ctx, u.String()); err != nil {
					return err
				}
			}
			old, err := q.GetOpenDigest(ctx, store.GetOpenDigestParams{UserID: u, GroupKey: key})
			if isNoRows(err) {
				return nil
			} else if err != nil {
				return err
			}
			var cur Digest
			_ = json.Unmarshal(old.Detail, &cur)
			if !cur.revert(tx) {
				return nil
			}
			raw, _ := json.Marshal(cur)
			_, err = q.UpsertDigest(ctx, store.UpsertDigestParams{
				UserID: u, ProjectID: &pid, EventID: old.EventID, GroupKey: key, Title: DigestTitle(conIdiomaDe(ctx, q, u), cur), Body: old.Body, Href: old.Href, Tx: old.Tx, Detail: raw,
			})
			return err
		}))
	}
	return errors.Join(failed...)
}

// DigestTitle es la frase del resumen: «12 lands de la tarea X».
func DigestTitle(ctx context.Context, d Digest) string {
	t := textos.EnjambreParteLands.T(ctx, d.Lands)
	if d.Task != "" {
		t += textos.EnjambreParteResumenTarea.T(ctx, d.Task)
	} else if len(d.Agents) == 1 {
		t += textos.EnjambreParteResumenAgente.T(ctx, d.Agents[0])
	}
	if d.Revertidos > 0 {
		t += ", " + textos.EnjambreParteHoyRevertidos.T(ctx, d.Revertidos)
	}
	return t
}

func (h *Hub) who(ctx context.Context, ev Event) (Who, error) {
	w := Who{Level: map[uuid.UUID]Level{}, Muted: map[uuid.UUID]bool{}}
	var err error
	needMembers := ev.Kind == KindIncident || ev.Kind == KindLand || ev.Kind == KindIssueOpened || ev.Kind == KindHistory
	if needMembers {
		if w.Members, err = h.dir.Members(ctx, ev.Project); err != nil {
			return w, err
		}
		subs, err := h.q.ListSubscriptions(ctx, ev.Project.ID)
		if err != nil {
			return w, err
		}
		isMember := map[uuid.UUID]bool{}
		for _, m := range w.Members {
			isMember[m] = true
		}
		for _, s := range subs {
			w.Level[s.UserID] = Level(s.Level)
			// Quien pulsó «Observar» en un proyecto público recibe lo mismo que un miembro, aunque no lo sea (capa de comunidad).
			if s.Explicit && Level(s.Level) != LevelSilent && !isMember[s.UserID] {
				isMember[s.UserID] = true
				w.Members = append(w.Members, s.UserID)
			}
		}
		for _, m := range w.Members {
			if _, ok := w.Level[m]; !ok {
				w.Level[m] = LevelExceptions
			}
		}
	}
	switch ev.Kind {
	case KindApproval, KindRevert, KindRepair, KindConcern, KindProposal, KindStalled, KindStuck, KindStall, KindDeployment, KindIssueOpened, KindHistory:
		if w.Approvers, err = h.dir.Approvers(ctx, ev.Project); err != nil {
			return w, err
		}
	}
	if ev.Kind == KindRevert || ev.Kind == KindRepair {
		if w.Author, err = h.authorAgent(ctx, ev); err != nil {
			return w, err
		}
	}
	switch ev.Kind {
	case KindIncident, KindRevert, KindRepair, KindConcern, KindStalled:
		human, _ := ev.Data["human"].(string)
		if w.Responsible, err = h.responsible(ctx, ev, human); err != nil {
			return w, err
		}
	case KindDecision:
		// Quien responde por el agente y, aparte, la persona que declaró el land (la Directory devuelve solo el primer acierto).
		if w.Responsible, err = h.dir.Responsible(ctx, ev.Project, ev.Actor, ""); err != nil {
			return w, err
		}
		if human, _ := ev.Data["human"].(string); human != "" {
			extra, err := h.dir.Responsible(ctx, ev.Project, "", human)
			if err != nil {
				return w, err
			}
			for _, u := range extra {
				if !containsID(w.Responsible, u) {
					w.Responsible = append(w.Responsible, u)
				}
			}
		}
	case KindStuck, KindStall:
		// Un atasco afecta a varios agentes: responde por cada uno su responsable.
		agents := stringList(ev.Data["agents"])
		if len(agents) == 0 && ev.Actor != "" {
			agents = []string{ev.Actor}
		}
		verified, _ := ev.Data["verified"].(map[string]any)
		for _, a := range agents {
			one := Event{Project: ev.Project, Actor: a, Data: map[string]any{"responsible": verified[a]}}
			rs, err := h.responsible(ctx, one, "")
			if err != nil {
				return w, err
			}
			for _, r := range rs {
				if !containsID(w.Responsible, r) {
					w.Responsible = append(w.Responsible, r)
				}
			}
		}
	}
	return w, nil
}

// authorAgent es la cuenta del agente que entró el cambio: a él le toca arreglarlo y sus avisos los lee por la API, MCP o jh.
// La que la organización vinculó a su nombre de jig o, sin vínculo, la que se llama así si responde por ella alguien del
// proyecto o su organización. Una «sesión/subagente» es la cuenta de la sesión.
func (h *Hub) authorAgent(ctx context.Context, ev Event) ([]uuid.UUID, error) {
	if ev.Actor == "" || ev.Project.OrgID == uuid.Nil {
		return nil, nil
	}
	id, err := autoria.CuentaDeNombre(ctx, h.q, ev.Project.OrgID, ev.Actor, "")
	if err != nil {
		return nil, err
	}
	var u store.User
	if id != nil {
		u, err = h.q.GetUser(ctx, *id)
	} else {
		session, _, _ := strings.Cut(ev.Actor, "/")
		u, err = antes.User(ctx, h.q, session)
	}
	if isNoRows(err) || err == nil && u.Kind != "agent" {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	if id == nil && (u.ResponsibleOrgID == nil || *u.ResponsibleOrgID != ev.Project.OrgID) {
		if u.ResponsibleUserID == nil {
			return nil, nil
		}
		members, err := h.dir.Members(ctx, ev.Project)
		if err != nil || !containsID(members, *u.ResponsibleUserID) {
			return nil, err
		}
	}
	return []uuid.UUID{u.ID}, nil
}

// responsible es quién responde por lo que pasó: el que jig comprobó con su token (P13, `Data["responsible"]`, «user:<uuid>» u
// «org:<uuid>») si puede leer el proyecto; si no, el de la cuenta autora del @N o el vinculado al nombre (internal/autoria).
func (h *Hub) responsible(ctx context.Context, ev Event, human string) ([]uuid.UUID, error) {
	id, _ := ev.Data["responsible"].(string)
	if org, _ := strings.CutPrefix(id, "org:"); org != id {
		return h.dir.Approvers(ctx, ev.Project)
	}
	if user, ok := strings.CutPrefix(id, "user:"); ok {
		if u, err := uuid.Parse(user); err == nil {
			members, err := h.dir.Members(ctx, ev.Project)
			if err != nil || containsID(members, u) {
				return []uuid.UUID{u}, err
			}
		}
	}
	if rs, err := h.responsibleOfChange(ctx, ev); err != nil || len(rs) > 0 {
		return rs, err
	}
	// En un cambio traído de git los nombres los escribió cualquiera: no señalan a ninguna cuenta.
	if ev.Tx > 0 {
		imported, err := h.q.IsImportedChange(ctx, store.IsImportedChangeParams{ProjectID: ev.Project.ID, Tx: int64(ev.Tx)})
		if err != nil || imported {
			return nil, err
		}
	}
	return h.dir.Responsible(ctx, ev.Project, ev.Actor, human)
}

// responsibleOfChange es quién responde por la cuenta que jighub tiene como autora del @N del aviso (lo que entró por jighub).
// Solo vale si el @N es de quien se habla: en una reversión el @N es el de la reversión y el actor, otro.
func (h *Hub) responsibleOfChange(ctx context.Context, ev Event) ([]uuid.UUID, error) {
	if ev.Tx == 0 {
		return nil, nil
	}
	rec, err := h.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: ev.Project.ID, Tx: int64(ev.Tx)})
	if isNoRows(err) || err == nil && ev.Actor != "" && rec.Agent != ev.Actor {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	c, err := autoria.DeCambio(ctx, h.q, ev.Project.ID, ev.Tx)
	if err != nil || c.Autor == nil {
		return nil, err
	}
	u, err := h.q.GetUser(ctx, *c.Autor)
	if err != nil {
		return nil, err
	}
	if u.Kind == "agent" {
		if u.ResponsibleUserID == nil {
			return h.dir.Approvers(ctx, ev.Project)
		}
		u.ID = *u.ResponsibleUserID
	}
	members, err := h.dir.Members(ctx, ev.Project)
	if err != nil || !containsID(members, u.ID) {
		return nil, err
	}
	return []uuid.UUID{u.ID}, nil
}

// stringList lee una lista de textos de los datos de un evento, que según de dónde vengan son []string o []any.
func stringList(v any) []string {
	switch l := v.(type) {
	case []string:
		return l
	case []any:
		var out []string
		for _, x := range l {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func containsID(l []uuid.UUID, u uuid.UUID) bool {
	for _, x := range l {
		if x == u {
			return true
		}
	}
	return false
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
