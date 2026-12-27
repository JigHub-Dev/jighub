// Package conv es el módulo de conversación de jighub: comentarios con markdown seguro, hilos, comentarios por línea
// del diff, edición y borrado con historial, reacciones, menciones con avisos, referencias cruzadas y línea de tiempo.
//
// Cuelga de cualquier objeto mediante un Subject (proyecto, tipo, clave): un land es ("land", "13"); Issues y
// Propuestas usarán ("issue", "7") y ("proposal", "3") sin tocar este paquete: solo registran su tipo con
// Service.Register para que `#7` y los avisos sepan a dónde apuntar. Guía de uso: docs/CONVERSACION.md.
//
// El paquete no decide permisos (eso es de Can() en la capa web): cada operación recibe a quien actúa, y las lecturas
// marcan en cada comentario si el Viewer puede editarlo o borrarlo.
package conv

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/mensaje"
	"jighub/internal/purgados"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Errores que las capas de arriba traducen a respuestas.
var (
	ErrEmpty      = idioma.NuevoError(textos.IssuesDConvVacio)
	ErrTooLong    = idioma.NuevoError(textos.IssuesDConvLargo)
	ErrNotFound   = idioma.NuevoError(textos.IssuesDConvNoExiste)
	ErrBadSubject = idioma.NuevoError(textos.IssuesDConvSinConversacion)
	ErrBadThread  = idioma.NuevoError(textos.IssuesDConvOtroHilo)
	ErrBadAnchor  = idioma.NuevoError(textos.IssuesDConvFueraDiff)
	ErrBadEmoji   = idioma.NuevoError(textos.IssuesDConvReaccionRara)
	ErrStale      = idioma.NuevoError(textos.IssuesDConvCambiado)
	ErrBadTask    = idioma.NuevoError(textos.IssuesDConvSinTarea)
	// ErrBadPending: un comentario pendiente solo puede ser un hilo nuevo por línea de un cambio, escrito por una persona.
	ErrBadPending = idioma.NuevoError(textos.IssuesDConvPendiente)
	// ErrNoPending: no hay nada que enviar.
	ErrNoPending = idioma.NuevoError(textos.IssuesDConvSinPendientes)
	// ErrNotYourThread: un agente intentó resolver o reabrir un hilo que no abrió (SetResolved).
	ErrNotYourThread = idioma.NuevoError(textos.IssuesDConvHiloAjeno)
)

// counted es un texto cuyo número es fijo.
func counted(t idioma.Con1[int], n int) idioma.Texto {
	return idioma.Nuevo(t.T(idioma.Con(context.Background(), string(idioma.EN)), n), t.T(idioma.Con(context.Background(), string(idioma.ES)), n))
}

// MaxBody es el tope de un comentario o descripción, en bytes.
const MaxBody = 40 << 10

// Emojis son las reacciones permitidas, en orden de aparición. La clave es lo que se guarda; el glifo, lo que se pinta.
var Emojis = []Emoji{
	{"+1", "👍", textos.IssuesDConvMeGusta.En(idioma.ES)}, {"-1", "👎", textos.IssuesDConvNoMeGusta.En(idioma.ES)}, {"risa", "😄", textos.IssuesDConvRisa.En(idioma.ES)}, {"celebrar", "🎉", textos.IssuesDConvCelebrar.En(idioma.ES)},
	{"confuso", "😕", textos.IssuesDConvConfuso.En(idioma.ES)}, {"corazon", "❤️", textos.IssuesDConvCorazon.En(idioma.ES)}, {"cohete", "🚀", textos.IssuesDConvCohete.En(idioma.ES)}, {"ojos", "👀", textos.IssuesDConvOjos.En(idioma.ES)},
}

// Emoji es una reacción posible. Label es su nombre en español; Name, el del idioma de quien mira.
type Emoji struct{ Key, Glyph, Label string }

var emojiNames = map[string]idioma.Texto{
	"+1":       textos.IssuesDConvMeGusta,
	"-1":       textos.IssuesDConvNoMeGusta,
	"risa":     textos.IssuesDConvRisa,
	"celebrar": textos.IssuesDConvCelebrar,
	"confuso":  textos.IssuesDConvConfuso,
	"corazon":  textos.IssuesDConvCorazon,
	"cohete":   textos.IssuesDConvCohete,
	"ojos":     textos.IssuesDConvOjos,
}

// Name es el nombre de la reacción en el idioma de ctx.
func (e Emoji) Name(ctx context.Context) string {
	if t, ok := emojiNames[e.Key]; ok {
		return t.T(ctx)
	}
	return e.Label
}

func validEmoji(k string) bool {
	for _, e := range Emojis {
		if e.Key == k {
			return true
		}
	}
	return false
}

// Project es lo que el módulo necesita saber de un proyecto para enlazar: su id y sus slugs.
type Project struct {
	ID      uuid.UUID
	OrgID   uuid.UUID
	OrgSlug string
	Slug    string
}

// Base es la ruta del proyecto, por ejemplo /equipo/jighub.
func (p Project) Base() string { return "/" + p.OrgSlug + "/" + p.Slug }

// Subject es el objeto del que cuelga una conversación.
type Subject struct {
	Project Project
	Kind    string
	Key     string
}

// Actor es quien hace algo: una persona, un agente (siempre con responsable) o el sistema.
type Actor struct {
	Kind   string // user | agent | system
	UserID *uuid.UUID
	Name   string
}

// User arma el Actor de una persona.
func User(id uuid.UUID, handle string) Actor { return Actor{Kind: "user", UserID: &id, Name: handle} }

// Agent arma el Actor de un agente por su nombre en jig.
func Agent(name string) Actor { return Actor{Kind: "agent", Name: name} }

// System es el Actor de lo que jighub hace solo.
var System = Actor{Kind: "system", Name: "jighub"}

func (a Actor) valid() bool {
	switch a.Kind {
	case "user":
		return a.UserID != nil && a.Name != ""
	case "agent", "system":
		return a.Name != ""
	}
	return false
}

// Kind describe un tipo de sujeto. Land viene registrado; Issues y Propuestas registran los suyos.
type Kind struct {
	Name string // "land", "issue", "proposal"
	// Ref es cómo se escribe en un texto: "@13" para un land, "#7" para un issue.
	Ref func(key string) string
	// Path es la ruta bajo la base del proyecto: "/cambio/13".
	Path func(key string) string
	// Exists dice si el objeto existe (para enlazar solo lo real). Nil se toma como «siempre».
	Exists func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) (bool, error)
	// Title es el texto corto del enlace (el motivo del land, el título del issue); vacío si no hay.
	Title func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) string
	// Found es Exists y Title para muchas claves de un proyecto a la vez: devuelve solo las que existen, con su título
	// (de_una_vez.go). Nil: se preguntan una por una.
	Found func(ctx context.Context, q store.Querier, projectID uuid.UUID, keys []string) (map[string]string, error)
	// Label es el nombre humano: «cambio», «issue».
	Label string
	// Locked dice si el objeto tiene su propio bloqueo puesto (el de un issue o una discusión), aparte del de conversación
	// (moderation.go). Nil: no tiene. Frena las reacciones nuevas.
	Locked func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) (bool, error)
	// Guard frena a actor cuando la moderación cerró o bloqueó el objeto: antes de editar un comentario o de cambiar la
	// descripción (guard.go; rewrite dice cuál). Nil: no frena nada más que el bloqueo de conversación.
	Guard func(ctx context.Context, sub Subject, actor Actor, rewrite bool) error
	// Subscribable dice que las personas pueden suscribirse o silenciar este tipo de sujeto (subscriptions.go). Quien comenta,
	// abre, es asignado o es mencionado queda suscrito solo.
	Subscribable bool
	// MuteAll ofrece además silenciar lo dirigido a la persona (SubMutedAll).
	MuteAll bool
	// EveryComment ofrece a quien sigue el sujeto pedir además cada comentario nuevo (cada_comentario.go).
	EveryComment bool
}

// Service reúne la base de datos y los tipos de sujeto registrados.
type Service struct {
	pool *pgxpool.Pool
	q    store.Querier

	mu    sync.RWMutex
	kinds map[string]Kind
	hook  Hook

	// CanUserRead dice si una cuenta puede leer un proyecto (la capa web lo pone con authz.Can). A quien no lo lee no se le
	// avisa (menciones, respuestas y lo demás lleva un extracto) ni se le suscribe por una mención. Nil: sin filtro.
	CanUserRead func(ctx context.Context, userID, projectID uuid.UUID) bool
	// RespondsFor dice si una persona responde hoy por una cuenta de agente (la capa web lo pone con authz.RespondsFor). Junto
	// con CanUserRead decide quién trata como propios los textos de un agente (purga.go). Sin una de las dos, nadie.
	RespondsFor func(ctx context.Context, person uuid.UUID, agent store.User) (bool, error)
	// Moderators son las personas con project.settings de un proyecto (la capa web lo pone). Con ello se sabe quién puede
	// confirmar que se elimine un texto ajeno y si quien lo pide está solo (segunda.go). Nil: nadie cuenta como solo.
	Moderators func(ctx context.Context, project uuid.UUID) ([]uuid.UUID, error)
	// LocalModerators son las que lo tienen por el proyecto o su organización, no solo por administrar la instalación
	// (también lo pone la capa web). Sin ello cuentan todas las de Moderators.
	LocalModerators func(ctx context.Context, project uuid.UUID) ([]uuid.UUID, error)
	// Member dice si una cuenta tiene un rol en el proyecto y Limits son los topes de avisos (avisos.go). Sin Limits, sin topes.
	Member func(ctx context.Context, userID, projectID uuid.UUID) bool
	Limits *NoticeLimits
	// Meter son los topes de lo que se escribe (accounts.TextLimit). Nil: sin topes.
	Meter Meter
	// Tip dice la punta de un proyecto, para fijar los enlaces a líneas sin `@N` (enlaces_lineas.go). Nil: quedan como se
	// escribieron.
	Tip TipFunc
	// PurgeEnabled elimina de verdad lo borrado (purga.go): con él, un borrado sigue contando en la cuota hasta que se
	// elimina; sin él, la cuota vuelve al borrar y nada se elimina.
	PurgeEnabled bool
	// Purged es la lista, fuera de la base, de lo eliminado para siempre: cada eliminación la anota (internal/purgados). Nil:
	// no se anota.
	Purged *purgados.List
}

// Tipos de escritura para los topes.
const (
	WriteComment    = "comment" // comentario, edición, descripción, revisión o título
	WriteIssue      = "issue"
	WriteDiscussion = "discussion"
	WriteLabel      = "label" // poner o quitar una etiqueta: no lleva texto, pero deja entrada en la línea de tiempo
	WriteNote       = "note"  // nota de un incidente
)

// Meter cuenta lo que escribe cada cuenta y lo que suma cada proyecto, y niega lo que pasa de sus topes. Se llama dentro de la
// transacción que guarda el texto.
type Meter interface {
	Charge(ctx context.Context, q *store.Queries, project, by uuid.UUID, kind string, bytes int) error
	Stored(ctx context.Context, q *store.Queries, project uuid.UUID, bytes int) error
	Release(ctx context.Context, q *store.Queries, project, by uuid.UUID, bytes int) error
	// Move pasa de un proyecto a otro lo que cuenta un texto de by que se traslada: out es lo que deja de contar en from e in
	// lo que ocupa en to.
	Move(ctx context.Context, q *store.Queries, from, to, by uuid.UUID, out, in int) error
}

// Repeater es lo que un Meter puede además hacer (antispam): negar el mismo texto con enlaces pegado una y otra vez.
type Repeater interface {
	Repeated(ctx context.Context, q *store.Queries, project, by uuid.UUID, body string) error
}

// repeatedIn pregunta, dentro de la transacción de q y después de ChargeIn (que ya puso en fila las escrituras de la cuenta), si
// ese texto de actor está repetido.
func (s *Service) repeatedIn(ctx context.Context, q *store.Queries, actor Actor, project uuid.UUID, body string) error {
	r, ok := s.Meter.(Repeater)
	if !ok || actor.Kind == "system" || actor.UserID == nil || ctx.Value(chargedKey{}) != nil {
		return nil
	}
	return r.Repeated(ctx, q, project, *actor.UserID, body)
}

// OpenCapper es un Meter que además cuenta cuántas cosas abiertas a la vez tiene una cuenta (accounts.TextLimit): reabrir
// también ocupa sitio, y no pasa por Charge.
type OpenCapper interface {
	CheckOpen(ctx context.Context, q store.Querier, project, by uuid.UUID, kind string) error
}

// CheckOpenIn aplica el tope de abiertas antes de reabrir, dentro de la transacción de q. kind: WriteIssue o WriteDiscussion.
func (s *Service) CheckOpenIn(ctx context.Context, q store.Querier, actor Actor, project uuid.UUID, kind string) error {
	capper, ok := s.Meter.(OpenCapper)
	if !ok || actor.Kind == "system" || actor.UserID == nil {
		return nil
	}
	return capper.CheckOpen(ctx, q, project, *actor.UserID, kind)
}

type movingKey struct{}

// Moving marca que lo que se escribe ya estaba abierto y solo cambia de sitio (un issue que pasa a discusión): no ocupa uno
// más en los topes de abiertos.
func Moving(ctx context.Context) context.Context { return context.WithValue(ctx, movingKey{}, true) }

// IsMoving dice si ctx viene de Moving.
func IsMoving(ctx context.Context) bool { v, _ := ctx.Value(movingKey{}).(bool); return v }

type chargedKey struct{}

// Charged marca un contexto cuya escritura ya se contó (el cuerpo de un issue que se contó al crearlo).
func Charged(ctx context.Context) context.Context { return context.WithValue(ctx, chargedKey{}, true) }

// ChargeIn cuenta dentro de la transacción de q una escritura de actor. Lo que escribe jighub solo no cuenta.
func (s *Service) ChargeIn(ctx context.Context, q *store.Queries, actor Actor, project uuid.UUID, kind string, bytes int) error {
	if s.Meter == nil || actor.Kind == "system" || actor.UserID == nil || ctx.Value(chargedKey{}) != nil {
		return nil
	}
	return s.Meter.Charge(ctx, q, project, *actor.UserID, kind, bytes)
}

// Charge es ChargeIn en su propia transacción, para lo que se guarda fuera de este módulo.
func (s *Service) Charge(ctx context.Context, actor Actor, project uuid.UUID, bytes int) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		return s.ChargeIn(ctx, q, actor, project, WriteComment, bytes)
	})
}

// WriteCharged guarda con f, en una sola transacción, un texto de bytes del tipo kind que actor escribe fuera de este módulo:
// si pasa de un tope, no se guarda nada.
func (s *Service) WriteCharged(ctx context.Context, actor Actor, project uuid.UUID, kind string, bytes int, f func(ctx context.Context, q *store.Queries) error) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := s.ChargeIn(ctx, q, actor, project, kind, bytes); err != nil {
			return err
		}
		return f(ctx, q)
	})
}

// DeleteWritten borra con f un texto que by escribió fuera de este módulo y, en la misma transacción, devuelve al proyecto
// los bytes que f dice que ocupaba.
func (s *Service) DeleteWritten(ctx context.Context, project, by uuid.UUID, f func(ctx context.Context, q *store.Queries) (int, error)) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		n, err := f(ctx, q)
		if err != nil {
			return err
		}
		return s.ReleaseIn(ctx, q, project, by, n)
	})
}

// StoredIn suma al proyecto, dentro de la transacción de q, texto importado.
func (s *Service) StoredIn(ctx context.Context, q *store.Queries, project uuid.UUID, bytes int) error {
	if s.Meter == nil {
		return nil
	}
	return s.Meter.Stored(ctx, q, project, bytes)
}

// Pool es la conexión del servicio, para quien registra con él y necesita su propia transacción; nil sin servicio.
func (s *Service) Pool() *pgxpool.Pool {
	if s == nil {
		return nil
	}
	return s.pool
}

// ReleaseIn devuelve al proyecto, dentro de la transacción de q, los bytes de un texto que by escribió y se borra.
func (s *Service) ReleaseIn(ctx context.Context, q *store.Queries, project, by uuid.UUID, bytes int) error {
	if s.Meter == nil {
		return nil
	}
	return s.Meter.Release(ctx, q, project, by, bytes)
}

// releaseComment devuelve lo que sumó un comentario: su texto, sus versiones anteriores y el contexto de su línea. Lo que no
// escribió una cuenta (un agente por su nombre en jig) no se sumó.
func (s *Service) releaseComment(ctx context.Context, q *store.Queries, c store.ConvComment) error {
	if c.AuthorID == nil {
		return nil
	}
	n, err := heldBytes(ctx, q, c)
	if err != nil {
		return err
	}
	return s.ReleaseIn(ctx, q, c.ProjectID, *c.AuthorID, n)
}

// heldBytes es lo que un comentario tiene sumado en su proyecto.
func heldBytes(ctx context.Context, q *store.Queries, c store.ConvComment) (int, error) {
	revs, err := q.ListRevisions(ctx, c.ID)
	if err != nil {
		return 0, err
	}
	n := len(c.Body) + len(c.AnchorCtx)
	for _, r := range revs {
		n += len(r.Body)
	}
	return n, nil
}

// reads dice si a la cuenta se le puede avisar de algo del proyecto.
func (s *Service) reads(ctx context.Context, userID, projectID uuid.UUID) bool {
	return s.CanUserRead == nil || s.CanUserRead(ctx, userID, projectID)
}

// Occurrence es algo que pasó en la conversación de un sujeto y ya quedó guardado: un comentario nuevo («comment») o una
// entrada de la línea de tiempo («closed», «reopened», «proposal_merged»…).
type Occurrence struct {
	Subject   Subject
	Actor     Actor
	Kind      string
	Data      map[string]any
	CommentID *uuid.UUID
	Body      string
}

// Hook recibe cada Occurrence tras confirmarse. Lo usan los webhooks; no debe bloquear ni devolver errores.
type Hook func(ctx context.Context, o Occurrence)

// SetHook conecta quien quiere enterarse de lo que pasa en las conversaciones.
func (s *Service) SetHook(h Hook) { s.hook = h }

// Tell es Announce con datos: el gancho necesita saber de qué se trata.
func (s *Service) Tell(ctx context.Context, sub Subject, actor Actor, kind string, data map[string]any) {
	s.occurred(context.WithoutCancel(ctx), Occurrence{Subject: sub, Actor: actor, Kind: kind, Data: data})
}

// OccurredDiscussionOpened es lo que anuncia quien abre una discusión, cuando su texto ya está guardado.
const OccurredDiscussionOpened = "discussion_opened"

// OccurredDiscussionClosed y OccurredDiscussionReopened los anuncia quien cierra o reabre una discusión, ya guardado.
const (
	OccurredDiscussionClosed   = "discussion_closed"
	OccurredDiscussionReopened = "discussion_reopened"
)

// Announce cuenta al gancho algo que no deja entrada propia en la línea de tiempo.
func (s *Service) Announce(ctx context.Context, sub Subject, actor Actor, kind string) {
	s.occurred(context.WithoutCancel(ctx), Occurrence{Subject: sub, Actor: actor, Kind: kind})
	if kind == OccurredDiscussionOpened {
		s.noticeAnnouncement(ctx, sub, actor)     // anuncios.go
		s.NoticeDiscussionTopics(ctx, sub, actor) // discusiones_temas.go, después: no repite el anuncio
	}
}

func (s *Service) occurred(ctx context.Context, o Occurrence) {
	if s.hook != nil {
		s.hook(ctx, o)
	}
	if name, _ := o.Data["label"].(string); name != "" && o.Kind == "labeled" {
		s.noticeTopics(ctx, o.Subject, o.Actor, name) // discusiones_temas.go: quien sigue esa etiqueta en las discusiones
	}
}

// New crea el servicio con el tipo "land" registrado.
func New(pool *pgxpool.Pool, q store.Querier) *Service {
	s := &Service{pool: pool, q: q, kinds: map[string]Kind{}}
	s.Register(landKind())
	s.Register(wikiKind()) // aquí, para que todo quien tenga el servicio rechace editarlas por los caminos genéricos
	s.Register(releaseKind())
	return s
}

// Register añade o reemplaza un tipo de sujeto.
func (s *Service) Register(k Kind) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kinds[k.Name] = k
}

// KindOf devuelve el tipo registrado.
func (s *Service) KindOf(name string) (Kind, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	k, ok := s.kinds[name]
	return k, ok
}

func (s *Service) subjectOK(sub Subject) error {
	if _, ok := s.KindOf(sub.Kind); !ok || sub.Key == "" || sub.Project.ID == uuid.Nil {
		return ErrBadSubject
	}
	return nil
}

func landKind() Kind {
	return Kind{
		Name:  "land",
		Label: "cambio",
		Ref:   func(key string) string { return "@" + key },
		Path:  func(key string) string { return "/cambio/" + key },
		Exists: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) (bool, error) {
			tx, err := strconv.ParseInt(key, 10, 64)
			if err != nil {
				return false, nil
			}
			_, err = q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: projectID, Tx: tx})
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			return err == nil, err
		},
		Title: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) string {
			tx, err := strconv.ParseInt(key, 10, 64)
			if err != nil {
				return ""
			}
			r, err := q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: projectID, Tx: tx})
			if err != nil {
				return ""
			}
			return mensaje.Titulo(r.Motive)
		},
		Found: func(ctx context.Context, q store.Querier, projectID uuid.UUID, keys []string) (map[string]string, error) {
			return FoundByNumber(keys, func(key string) (int64, bool) {
				tx, err := strconv.ParseInt(key, 10, 64)
				return tx, err == nil
			}, func(txs []int64) (map[int64]string, error) {
				rows, err := q.GetTrunkRecords(ctx, store.GetTrunkRecordsParams{ProjectID: projectID, Txs: txs})
				titles := make(map[int64]string, len(rows))
				for _, r := range rows {
					titles[r.Tx] = mensaje.Titulo(r.Motive)
				}
				return titles, err
			})
		},
	}
}

// inTx corre f dentro de una transacción con un Querier ligado a ella.
func (s *Service) inTx(ctx context.Context, f func(ctx context.Context, q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, end := db.WithTx(ctx, tx)
	defer end()
	q := store.New(tx)
	if err := guarded(in, q); err != nil {
		return err
	}
	if err := f(in, q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func checkBody(b string) (string, error) {
	b = strings.ReplaceAll(strings.TrimSpace(b), "\r\n", "\n")
	if b == "" {
		return "", ErrEmpty
	}
	if len(b) > MaxBody {
		return "", ErrTooLong
	}
	return b, nil
}

func ptr[T any](v T) *T { return &v }

func (a Actor) String() string { return fmt.Sprintf("%s:%s", a.Kind, a.Name) }
