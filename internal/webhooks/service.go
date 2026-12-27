package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/idioma"
	"jighub/internal/labels"
	"jighub/internal/retencion"
	"jighub/internal/secret"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

// Errores de validación que las capas de arriba traducen a respuestas.
var (
	ErrName     = idioma.NuevoError(textos.EnjambreAccesoHookNombre)
	ErrURL      = idioma.NuevoError(textos.EnjambreAccesoHookDireccion)
	ErrFormat   = idioma.NuevoError(textos.EnjambreAccesoHookFormato)
	ErrEvents   = idioma.NuevoError(textos.EnjambreAccesoHookEventos)
	ErrLabels   = idioma.NuevoError(textos.EnjambreAccesoHookEtiquetas)
	ErrPaths    = idioma.NuevoError(textos.EnjambreAccesoHookRutas)
	ErrTrunks   = idioma.NuevoError(textos.EnjambreAccesoHookTroncos)
	ErrNotFound = idioma.NuevoError(textos.EnjambreAccesoHookNoExiste)
	ErrLimit    = idioma.NuevoError(textos.EnjambreAccesoHookDemasiados)
)

// UnknownEventError dice que un tipo de evento pedido no existe.
type UnknownEventError struct{ Name string }

func (e *UnknownEventError) Error() string { return e.Mensaje(idioma.Con(context.Background(), "es")) }

// Mensaje es el error en el idioma de ctx.
func (e *UnknownEventError) Mensaje(ctx context.Context) string {
	return textos.EnjambreAccesoHookEventoNoExiste.T(ctx, e.Name)
}

// Mensaje es lo que la web enseña de un error de este paquete.
func Mensaje(ctx context.Context, err error) string {
	var own interface{ Mensaje(context.Context) string }
	if errors.As(err, &own) {
		return own.Mensaje(ctx)
	}
	return idioma.Mensaje(ctx, err)
}

// Límites.
const (
	MaxPerScope     = 20
	MaxLabels       = 10 // etiquetas del filtro de un webhook
	MaxPathFilters  = 10 // rutas del filtro de un webhook
	MaxTrunkFilters = 10 // troncos del filtro de un webhook
	MaxFailures     = 5  // entregas seguidas que agotaron sus reintentos antes de pausar
	MaxAttempts     = 6  // intentos por entrega
	requestTimeout  = 10 * time.Second
	excerptMaxBytes = 1024
)

// Enqueuer encola el trabajo de entregar una entrega ya guardada. Lo implementa jobs (River).
type Enqueuer interface {
	// Enqueue encola con prioridad 1 (la más alta) a 4.
	Enqueue(ctx context.Context, deliveryID uuid.UUID, priority int) error
}

// Service guarda webhooks y entregas, y las despacha.
type Service struct {
	// OnPaused cuenta fuera que un webhook se pausó solo (Bridge.WebhookPaused). Nil: solo se avisa en la bandeja.
	OnPaused func(ctx context.Context, w store.Webhook, code string, failures int)
	q        store.Querier
	master   []byte
	baseURL  string
	enq      Enqueuer
	client   *deliverClient
	now      func() time.Time
	manual   manualQuota // pruebas y reenvíos por webhook (cupo.go)
	// Inline entrega en el acto, sin cola: solo para pruebas.
	Inline bool
	// Ritmo por destino y tope diario por dueño (Config).
	perHost, perOwnerDay int
	telegramAPI          string // la Bot API; solo las pruebas la cambian
	// Counts cuenta lo del parte diario (diario.go). Sin él no sale ninguno.
	Counts DailyCounter
}

// Config son los ajustes de despliegue del servicio.
type Config struct {
	// MasterKey cifra los secretos en la base (32 bytes).
	MasterKey []byte
	BaseURL   string
	// AllowPrivate permite destinos http y de red privada (desarrollo, instalaciones internas). Por defecto no.
	AllowPrivate bool
	// PerHostPerMinute es cuántas entregas por minuto recibe un destino, sean de quien sean (las demás esperan), y
	// PerOwnerPerDay, cuántos intentos al día salen por dueño de organizaciones. 0: sin tope.
	PerHostPerMinute, PerOwnerPerDay int
	// TelegramAPI cambia la dirección de la Bot API en las pruebas. Vacío: la de Telegram.
	TelegramAPI string
}

// New crea el servicio.
func New(q store.Querier, cfg Config) *Service {
	s := &Service{q: q, master: cfg.MasterKey, baseURL: strings.TrimRight(cfg.BaseURL, "/"), now: time.Now, client: newClient(cfg.AllowPrivate),
		perHost: cfg.PerHostPerMinute, perOwnerDay: cfg.PerOwnerPerDay, telegramAPI: telegramAPI}
	if cfg.TelegramAPI != "" {
		s.telegramAPI = strings.TrimRight(cfg.TelegramAPI, "/")
	}
	return s
}

// SetEnqueuer conecta la cola de trabajos (nace después que el servicio).
func (s *Service) SetEnqueuer(e Enqueuer) { s.enq = e }

// IsChat dice si el formato es un mensaje de chat; esos reciben por defecto solo excepciones.
func IsChat(format string) bool {
	return format == "slack" || format == "discord" || format == "teams" || format == FormatTelegram
}

// Hook es un webhook tal como lo ven las capas de arriba: sin el secreto de firma y con la dirección tapada (MaskURL).
type Hook struct {
	ID           uuid.UUID
	OrgID        uuid.UUID
	ProjectID    *uuid.UUID
	Name         string
	URL          string
	Chat         string // solo Telegram; el token no sale nunca del servicio
	Format       string
	Events       []string
	Labels       []string // filtro: solo eventos de sujetos con alguna de estas etiquetas; vacío: sin filtro
	Paths        []string // filtro: los avisos de cambios del tronco, solo si tocan alguna de estas rutas (rutas.go)
	Trunks       []string // filtro: los eventos de un tronco, solo si es alguno de estos (troncos_filtro.go); vacío: sin filtro
	Template     string   // cuerpo propio del formato json (template.go); vacío: el evento completo
	SecretHint   string
	Active       bool
	PausedAt     *time.Time
	PausedReason string
	Failures     int
	CreatedAt    time.Time
	Daily        *Daily // parte diario (diario.go); nil: apagado
}

// Paused dice si el webhook está pausado por fallos.
func (h Hook) Paused() bool { return h.PausedAt != nil }

func hookOf(w store.Webhook) Hook {
	h := Hook{ID: w.ID, OrgID: w.OrgID, ProjectID: w.ProjectID, Name: w.Name, URL: MaskURL(w.Url), Chat: w.TelegramChat, Format: w.Format, Events: emitted(w.Events), Labels: append([]string{}, w.Labels...), Paths: append([]string{}, w.Paths...), SecretHint: w.SecretHint, Template: w.BodyTemplate, Trunks: append([]string{}, w.Trunks...),
		Active: w.Active, PausedReason: w.PausedReason, Failures: int(w.Failures), CreatedAt: w.CreatedAt.Time}
	if w.PausedAt.Valid {
		t := w.PausedAt.Time
		h.PausedAt = &t
	}
	if w.DailyHour != nil {
		h.Daily = &Daily{Hour: int(*w.DailyHour), Zone: w.DailyZone}
	}
	return h
}

// Input es lo que se pide para crear o editar un webhook.
type Input struct {
	Name   string
	URL    string
	Format string
	Events []string
	// Labels filtra por etiqueta (nombres del proyecto); vacío recibe todos los eventos del webhook.
	Labels []string
	// Paths filtra los avisos de cambios del tronco por las rutas que tocan (archivo, carpeta/ o patrón); vacío: sin filtro.
	Paths []string
	// Trunks filtra por tronco los eventos que son de uno (nombre o patrón); vacío: sin filtro.
	Trunks []string
	// Template es la plantilla del cuerpo; solo con el formato json. Vacía: se envía el evento completo.
	Template string
	// Chat y Token son de Telegram (en lugar de URL). Token vacío al editar conserva el que había.
	Chat, Token string
}

// Scope dice dónde vive un webhook: en un proyecto, o en toda la organización si ProjectID es nil.
type Scope struct {
	OrgID     uuid.UUID
	ProjectID *uuid.UUID
}

func (s *Service) clean(in Input) (Input, error) {
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	if n := len([]rune(in.Name)); n < 1 || n > 80 {
		return in, ErrName
	}
	if in.Format == "" {
		in.Format = "json"
	}
	if in.Format != "json" && !IsChat(in.Format) {
		return in, ErrFormat
	}
	if in.Template = normalizeTemplate(in.Template); in.Template != "" {
		if in.Format != "json" {
			return in, ErrTemplateFormat
		}
		if _, err := ParseTemplate(in.Template); err != nil {
			return in, err
		}
	}
	if in.Format == FormatTelegram {
		var err error
		if in, err = s.cleanTelegram(in); err != nil {
			return in, err
		}
	} else {
		in.Chat, in.Token = "", ""
		if isTelegramHost(in.URL) { // la ruta llevaría el token del bot a la columna en claro
			return in, ErrURLIsTelegram
		}
		// Lo que se enseña (tapado) no es una dirección a la que entregar.
		if err := s.client.checkURL(in.URL); err != nil || strings.Contains(in.URL, hidden) {
			return in, ErrURL
		}
	}
	seen := map[string]bool{}
	var ev []string
	for _, e := range in.Events {
		e = strings.TrimSpace(e)
		if e == "" || seen[e] {
			continue
		}
		if e == Ping || !KnownType(e) {
			return in, &UnknownEventError{Name: e}
		}
		seen[e] = true
		ev = append(ev, e)
	}
	if len(ev) == 0 {
		return in, ErrEvents
	}
	if seen[Wildcard] { // los que hay que marcar se quedan junto al comodín
		ev = append([]string{Wildcard}, slices.DeleteFunc(ev, func(e string) bool { return !Explicit(e) })...)
	}
	in.Events = ev
	labels, err := cleanLabels(in.Labels)
	if err != nil {
		return in, err
	}
	in.Labels = labels
	if in.Paths, err = CleanPaths(in.Paths); err != nil {
		return in, err
	}
	if in.Trunks, err = CleanTrunks(in.Trunks); err != nil {
		return in, err
	}
	return in, nil
}

// cleanLabels recorta los nombres, descarta los vacíos y los repetidos (sin distinguir mayúsculas) y valida lo que queda.
func cleanLabels(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, l := range in {
		l = strings.TrimSpace(l)
		if l == "" || seen[strings.ToLower(l)] {
			continue
		}
		if !labels.ValidName(l) { // la misma regla que el nombre de una etiqueta
			return nil, ErrLabels
		}
		seen[strings.ToLower(l)] = true
		out = append(out, l)
	}
	if len(out) > MaxLabels {
		return nil, ErrLabels
	}
	return out, nil
}

// labelsMatch dice si un webhook con ese filtro de etiquetas recibe un evento cuyo sujeto lleva esas etiquetas: sin filtro
// recibe todo; con filtro, solo si hay al menos una etiqueta en común (sin distinguir mayúsculas).
func labelsMatch(filter, subject []string) bool {
	if len(filter) == 0 {
		return true
	}
	for _, f := range filter {
		for _, l := range subject {
			if strings.EqualFold(strings.TrimSpace(f), strings.TrimSpace(l)) {
				return true
			}
		}
	}
	return false
}

// labelable dice si el sujeto de ese tipo de evento puede llevar etiquetas (y por tanto el filtro por etiqueta aplica).
func labelable(typ string) bool {
	switch typ {
	case LandCreated, CheckReported, IssueOpened, IssueClosed, IssueReopened, CommentCreated, CommentEdited, CommentDeleted,
		ProposalOpened, ProposalUpdated, ProposalMerged, ProposalClosed, ProposalReopened, ProposalAutoMergeCanceled, ConversationLocked, ConversationUnlocked,
		ReviewRequested, ReviewRequestRemoved, ReviewSubmitted, ReviewDismissed, ConcernResolved,
		AssigneeAdded, AssigneeRemoved, LabelAdded, LabelRemoved, PlanCreated, PlanCompleted:
		return true
	}
	return false
}

// Create crea un webhook y devuelve su secreto de firma, que no se vuelve a mostrar.
func (s *Service) Create(ctx context.Context, sc Scope, by *uuid.UUID, in Input) (Hook, string, error) {
	in, err := s.clean(in)
	if err != nil {
		return Hook{}, "", err
	}
	if in.Format == FormatTelegram && in.Token == "" {
		return Hook{}, "", ErrTelegramToken
	}
	agent, err := s.mayAim(ctx, sc.OrgID, sc.ProjectID, in.Events)
	if err != nil {
		return Hook{}, "", err
	}
	sec := secret.New("whsec_", 32)
	sealed, err := seal(s.master, sec)
	if err != nil {
		return Hook{}, "", err
	}
	var w store.Webhook
	err = s.atomic(ctx, func(ctx context.Context) error {
		if err := s.roomInScope(ctx, sc); err != nil {
			return err
		}
		row, err := s.q.InsertWebhook(ctx, store.InsertWebhookParams{ // sin dirección: cifrada va atada a la fila
			OrgID: sc.OrgID, ProjectID: sc.ProjectID, Name: in.Name, Format: in.Format, Events: in.Events,
			SecretSealed: sealed, SecretHint: sec[len(sec)-4:], CreatedBy: by, Labels: in.Labels, Paths: in.Paths, BodyTemplate: in.Template, Trunks: in.Trunks,
		})
		if err != nil {
			return err
		}
		if agent != uuid.Nil {
			if err := s.q.SetWebhookAgents(ctx, store.SetWebhookAgentsParams{ID: row.ID, AgentAuthors: []uuid.UUID{agent}}); err != nil {
				return err
			}
		}
		w, err = s.sealURL(ctx, row.ID, in.URL)
		if err == nil && in.Format == FormatTelegram { // el token se ata a la fila: va después de crearla
			w, err = s.setTelegram(ctx, w.ID, in, nil)
		}
		return err
	})
	if err != nil {
		return Hook{}, "", err
	}
	s.noticeOrg(ctx, w, "creó") // idioma: no
	return hookOf(s.opened(w)), sec, nil
}

// roomInScope comprueba que cabe otro webhook en el ámbito. Se llama dentro de la transacción del alta, que queda en fila
// con las demás del mismo ámbito: dos a la vez no cuentan el mismo hueco.
func (s *Service) roomInScope(ctx context.Context, sc Scope) error {
	key := sc.OrgID
	if sc.ProjectID != nil {
		key = *sc.ProjectID
	}
	if err := s.q.LockWebhookScope(ctx, key); err != nil {
		return err
	}
	n, err := s.countScope(ctx, sc)
	if err == nil && n >= MaxPerScope {
		err = ErrLimit
	}
	return err
}

func (s *Service) countScope(ctx context.Context, sc Scope) (int, error) {
	var list []store.Webhook
	var err error
	if sc.ProjectID != nil {
		list, err = s.q.ListProjectWebhooks(ctx, sc.ProjectID)
	} else {
		list, err = s.q.ListOrgWebhooks(ctx, sc.OrgID)
	}
	return len(list), err
}

// List devuelve los webhooks de un proyecto o de una organización.
func (s *Service) List(ctx context.Context, sc Scope) ([]Hook, error) {
	var list []store.Webhook
	var err error
	if sc.ProjectID != nil {
		list, err = s.q.ListProjectWebhooks(ctx, sc.ProjectID)
	} else {
		list, err = s.q.ListOrgWebhooks(ctx, sc.OrgID)
	}
	if err != nil {
		return nil, err
	}
	out := make([]Hook, 0, len(list))
	for _, w := range list {
		out = append(out, hookOf(s.opened(w)))
	}
	return out, nil
}

// Get devuelve un webhook; ErrNotFound si no existe.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Hook, error) {
	w, err := s.q.GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Hook{}, ErrNotFound
	} else if err != nil {
		return Hook{}, err
	}
	return hookOf(s.opened(w)), nil
}

// Update cambia nombre, dirección, formato, eventos, filtro de etiquetas y plantilla (vacía: se quita). Con la dirección vacía, o la tapada que se enseña,
// se conserva la que había. En Telegram, lo mismo con el token vacío, y también el chat.
func (s *Service) Update(ctx context.Context, id uuid.UUID, in Input) (Hook, error) {
	old, err := s.q.GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Hook{}, ErrNotFound
	} else if err != nil {
		return Hook{}, err
	}
	old = s.opened(old)
	rawURL, rawToken := in.URL, strings.TrimSpace(in.Token)
	wasTelegram, toTelegram := old.Format == FormatTelegram, in.Format == FormatTelegram
	sameURL := in.URL == "" || in.URL == old.Url || in.URL == MaskURL(old.Url)
	var keep []byte
	switch {
	case toTelegram:
		if sameURL {
			in.URL = ""
		}
		if wasTelegram {
			keep = old.TokenSealed
			if in.Chat == "" {
				in.Chat = old.TelegramChat
			}
		}
	case wasTelegram && sameURL: // al salir de Telegram hace falta una dirección nueva
		return Hook{}, ErrURL
	case in.URL == "" || in.URL == MaskURL(old.Url):
		in.URL = old.Url
	}
	in, err = s.clean(in)
	if err != nil {
		return Hook{}, err
	}
	if toTelegram && in.Token == "" && len(keep) == 0 {
		return Hook{}, ErrTelegramToken
	}
	agents, err := s.aim(ctx, old, in, rawURL, rawToken)
	if err != nil {
		return Hook{}, err
	}
	var w store.Webhook
	err = s.atomic(ctx, func(ctx context.Context) error {
		if !slices.Equal(agents, old.AgentAuthors) {
			if err := s.q.SetWebhookAgents(ctx, store.SetWebhookAgentsParams{ID: id, AgentAuthors: agents}); err != nil {
				return err
			}
		}
		// El parte es de los chats, y a un destino nuevo solo lo manda una persona.
		if old.DailyHour != nil && (!IsChat(in.Format) || actingAgent(ctx) != uuid.Nil && redirects(old, in, rawToken)) {
			if err := s.dailyOff(ctx, id); err != nil {
				return err
			}
		}
		if wasTelegram || toTelegram {
			if _, err := s.setTelegram(ctx, id, in, keep); err != nil {
				return err
			}
		}
		if _, err := s.q.UpdateWebhook(ctx, store.UpdateWebhookParams{ID: id, Name: in.Name, Format: in.Format, Events: in.Events, Labels: in.Labels, Paths: in.Paths, BodyTemplate: in.Template, Trunks: in.Trunks}); err != nil {
			return err
		}
		var err error
		w, err = s.sealURL(ctx, id, in.URL)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Hook{}, ErrNotFound
	} else if err != nil {
		return Hook{}, err
	}
	w = s.opened(w) // edited compara direcciones: lo cifrado cambia en cada escritura
	if edited(old, w) || toTelegram && in.Token != "" {
		s.noticeOrg(ctx, w, "cambió") // idioma: no
	}
	return hookOf(w), nil
}

// Delete borra el webhook y su historial.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	w, err := s.q.GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	if err := s.q.DeleteWebhook(ctx, id); err != nil {
		return err
	}
	s.noticeOrg(ctx, w, "borró") // idioma: no
	return nil
}

// RotateSecret emite un secreto nuevo y lo devuelve. El anterior sigue firmando las entregas 24 horas, junto al nuevo.
func (s *Service) RotateSecret(ctx context.Context, id uuid.UUID) (string, error) {
	w, err := s.q.GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	} else if err != nil {
		return "", err
	}
	sec := secret.New("whsec_", 32)
	sealed, err := seal(s.master, sec)
	if err != nil {
		return "", err
	}
	agent, err := s.mayAim(ctx, w.OrgID, w.ProjectID, w.Events)
	if err != nil {
		return "", err
	}
	if err := s.atomic(ctx, func(ctx context.Context) error {
		if agent != uuid.Nil {
			w.AgentAuthors = withAgent(w.AgentAuthors, agent)
			if err := s.q.SetWebhookAgents(ctx, store.SetWebhookAgentsParams{ID: id, AgentAuthors: w.AgentAuthors}); err != nil {
				return err
			}
		}
		return s.q.SetWebhookSecret(ctx, store.SetWebhookSecretParams{ID: id, SecretSealed: sealed, SecretHint: sec[len(sec)-4:]})
	}); err != nil {
		return "", err
	}
	s.noticeOrg(ctx, w, "rotó el secreto de") // idioma: no
	return sec, nil
}

// SetActive enciende o apaga el webhook; encender también quita una pausa por fallos y reinicia la cuenta.
func (s *Service) SetActive(ctx context.Context, id uuid.UUID, on bool) (Hook, error) {
	old, err := s.q.GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Hook{}, ErrNotFound
	} else if err != nil {
		return Hook{}, err
	}
	agent := uuid.Nil
	if on && (!old.Active || old.PausedAt.Valid) { // volver a encender es volver a mandar
		if agent, err = s.mayAim(ctx, old.OrgID, old.ProjectID, old.Events); err != nil {
			return Hook{}, err
		}
	}
	var w store.Webhook
	err = s.atomic(ctx, func(ctx context.Context) error {
		if agent != uuid.Nil {
			if err := s.q.SetWebhookAgents(ctx, store.SetWebhookAgentsParams{ID: id, AgentAuthors: withAgent(old.AgentAuthors, agent)}); err != nil {
				return err
			}
		}
		// Un agente que vuelve a encender el webhook no reenciende con él el parte diario: eso es de una persona.
		if on && (!old.Active || old.PausedAt.Valid) && old.DailyHour != nil && actingAgent(ctx) != uuid.Nil {
			if err := s.dailyOff(ctx, id); err != nil {
				return err
			}
		}
		var err error
		w, err = s.q.SetWebhookActive(ctx, store.SetWebhookActiveParams{ID: id, Active: on})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Hook{}, ErrNotFound
	} else if err != nil {
		return Hook{}, err
	}
	if old.Active != w.Active || old.PausedAt.Valid && !w.PausedAt.Valid {
		change := "apagó" // idioma: no
		if on {
			change = "encendió" // idioma: no
		}
		s.noticeOrg(ctx, w, change)
	}
	return hookOf(s.opened(w)), nil
}

// Delivery es una entrega tal como la ven las capas de arriba.
type Delivery struct {
	ID              uuid.UUID
	WebhookID       uuid.UUID
	EventID         uuid.UUID
	EventType       string
	Payload         json.RawMessage
	State           string // pending | delivered | failed
	Attempts        int
	StatusCode      int
	Error           string
	ResponseExcerpt string
	Headers         Headers // del último intento (cabeceras.go)
	DurationMs      int
	Log             []Attempt
	RedeliveryOf    *uuid.UUID
	CreatedAt       time.Time
	LastAttemptAt   *time.Time
	DeliveredAt     *time.Time
	waits           []paced // lo que se espera tras cada intento (deliver.go)
}

// Attempt es un intento de entrega.
type Attempt struct {
	N      int       `json:"n"`
	At     time.Time `json:"at"`
	Status int       `json:"status,omitempty"`
	Ms     int       `json:"ms"`
	Error  string    `json:"error,omitempty"`
}

func deliveryOf(d store.WebhookDelivery) Delivery {
	o := Delivery{ID: d.ID, WebhookID: d.WebhookID, EventID: d.EventID, EventType: d.EventType, Payload: tapado.JSON(d.Payload), State: d.State, Attempts: int(d.Attempts),
		Error: d.Error, ResponseExcerpt: d.ResponseExcerpt, RedeliveryOf: d.RedeliveryOf, CreatedAt: d.CreatedAt.Time}
	if d.StatusCode != nil {
		o.StatusCode = int(*d.StatusCode)
	}
	if d.DurationMs != nil {
		o.DurationMs = int(*d.DurationMs)
	}
	if d.LastAttemptAt.Valid {
		t := d.LastAttemptAt.Time
		o.LastAttemptAt = &t
	}
	if d.DeliveredAt.Valid {
		t := d.DeliveredAt.Time
		o.DeliveredAt = &t
	}
	_ = json.Unmarshal(d.AttemptLog, &o.Log)
	_ = json.Unmarshal(d.AttemptLog, &o.waits)
	_ = json.Unmarshal(d.Headers, &o.Headers)
	return o
}

// Deliveries devuelve el historial del más nuevo al más viejo. `before` es el cursor (vacío: desde el principio); la
// segunda salida es el cursor de la página siguiente, vacío si no hay más.
func (s *Service) Deliveries(ctx context.Context, id uuid.UUID, before Cursor, limit int) ([]Delivery, *Cursor, error) {
	return s.DeliveriesWhere(ctx, id, DeliveryFilter{}, before, limit)
}

// DeliveryStates son los estados en los que puede estar una entrega.
var DeliveryStates = []string{"pending", "delivered", "failed"}

// DeliveryFilter acota el historial; un campo vacío no acota.
type DeliveryFilter struct {
	State string // uno de DeliveryStates
	Event string // un tipo de evento, o Ping
}

// DeliveriesWhere es Deliveries con solo las que pasan el filtro.
func (s *Service) DeliveriesWhere(ctx context.Context, id uuid.UUID, f DeliveryFilter, before Cursor, limit int) ([]Delivery, *Cursor, error) {
	var only, event *string
	if f.State != "" {
		only = &f.State
	}
	if f.Event != "" {
		event = &f.Event
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	at := before.At
	if at.IsZero() {
		at = s.now().Add(time.Hour)
	}
	bid := before.ID
	if bid == uuid.Nil {
		bid = uuid.MustParse("ffffffff-ffff-ffff-ffff-ffffffffffff")
	}
	rows, err := s.q.ListDeliveries(ctx, store.ListDeliveriesParams{WebhookID: id, BeforeAt: pgtype.Timestamptz{Time: at, Valid: true}, BeforeID: bid, State: only, Event: event, MaxRows: int32(limit + 1)})
	if err != nil {
		return nil, nil, err
	}
	var next *Cursor
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		next = &Cursor{At: last.CreatedAt.Time, ID: last.ID}
	}
	out := make([]Delivery, 0, len(rows))
	visible, err := s.readerSight(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range rows {
		if ok, err := visible(ctx, r); err != nil {
			return nil, nil, err
		} else if !ok {
			continue
		}
		if err := s.withdraw(ctx, &r); err != nil {
			return nil, nil, err
		}
		out = append(out, deliveryOf(r))
	}
	return out, next, nil
}

// Cursor de una página del historial: la entrega desde la que sigue (excluida).
type Cursor struct {
	At time.Time
	ID uuid.UUID
}

// GetDelivery devuelve una entrega.
func (s *Service) GetDelivery(ctx context.Context, id uuid.UUID) (Delivery, error) {
	d, err := s.q.GetDelivery(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, ErrNotFound
	} else if err != nil {
		return Delivery{}, err
	}
	visible, err := s.readerSight(ctx, d.WebhookID)
	if err != nil {
		return Delivery{}, err
	}
	if ok, err := visible(ctx, d); err != nil {
		return Delivery{}, err
	} else if !ok {
		return Delivery{}, ErrNotFound
	}
	if err := s.withdraw(ctx, &d); err != nil {
		return Delivery{}, err
	}
	return deliveryOf(d), nil
}

// readerSight filtra para quien lee: un agente no ve en un webhook de organización las entregas de un proyecto que no puede ver.
func (s *Service) readerSight(ctx context.Context, id uuid.UUID) (func(context.Context, store.WebhookDelivery) (bool, error), error) {
	all := func(context.Context, store.WebhookDelivery) (bool, error) { return true, nil }
	agent := actingAgent(ctx)
	if agent == uuid.Nil {
		return all, nil
	}
	w, err := s.q.GetWebhook(ctx, id)
	if err != nil {
		return nil, err
	}
	if w.ProjectID != nil {
		return all, nil
	}
	v := s.sightOf(agent)
	return func(ctx context.Context, d store.WebhookDelivery) (bool, error) {
		return v.sees(ctx, d.ProjectID, d.EventType)
	}, nil
}

// Redeliver crea una entrega nueva con el mismo evento y la encola. Sirve también si el webhook estaba pausado.
func (s *Service) Redeliver(ctx context.Context, deliveryID uuid.UUID) (Delivery, error) {
	d, w, agent, err := s.redeliver(ctx, deliveryID)
	if err == nil && agent != uuid.Nil {
		s.noticeOrg(ctx, w, "reenvió una entrega de") // idioma: no
	}
	return d, err
}

// redeliver es Redeliver sin el aviso a las dueñas: una tanda avisa una sola vez. agent no es uuid.Nil cuando lo pide un
// agente en un webhook de organización.
func (s *Service) redeliver(ctx context.Context, deliveryID uuid.UUID) (out Delivery, w store.Webhook, agent uuid.UUID, err error) {
	old, err := s.q.GetDelivery(ctx, deliveryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, w, agent, ErrNotFound
	} else if err != nil {
		return out, w, agent, err
	}
	if err := s.withdraw(ctx, &old); err != nil {
		return out, w, agent, err
	}
	w, err = s.q.GetWebhook(ctx, old.WebhookID)
	if err != nil {
		return out, w, agent, err
	}
	agent, err = s.mayAim(ctx, w.OrgID, w.ProjectID, w.Events) // reenviar es entregar datos
	if err != nil {
		return out, w, agent, err
	}
	if agent != uuid.Nil {
		if ok, err := s.sightOf(agent).sees(ctx, old.ProjectID, old.EventType); err != nil {
			return out, w, agent, err
		} else if !ok {
			return out, w, agent, ErrAgentSight
		}
	}
	if err := s.room(ctx, w.ID); err != nil {
		return out, w, agent, err
	}
	if !s.manual.take(w.OrgID, w.ID, s.now()) {
		return out, w, agent, ErrTooMany
	}
	d, err := s.insertAndEnqueue(ctx, store.InsertDeliveryParams{WebhookID: old.WebhookID, EventID: old.EventID, EventType: old.EventType, Payload: old.Payload, RedeliveryOf: &old.ID, ProjectID: old.ProjectID})
	if err != nil {
		return out, w, agent, err
	}
	return deliveryOf(d), w, agent, nil
}

// SendPing manda un evento de prueba y devuelve su entrega.
func (s *Service) SendPing(ctx context.Context, id uuid.UUID, org store.Organization, p *store.Project, actor string) (Delivery, error) {
	w, err := s.q.GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, ErrNotFound
	} else if err != nil {
		return Delivery{}, err
	}
	if err := s.room(ctx, w.ID); err != nil {
		return Delivery{}, err
	}
	if !s.manual.take(w.OrgID, w.ID, s.now()) {
		return Delivery{}, ErrTooMany
	}
	env := s.envelope(Ping, org, p, actor, map[string]any{"hook_id": w.ID.String(), "message": "Prueba de jighub"}) // idioma: no
	raw, _ := json.Marshal(env)
	d, err := s.insertAndEnqueue(ctx, store.InsertDeliveryParams{WebhookID: w.ID, EventID: uuid.MustParse(env.ID), EventType: Ping, Payload: raw})
	if err != nil {
		return Delivery{}, err
	}
	return deliveryOf(d), nil
}

// Event es un hecho que puede disparar webhooks.
type Event struct {
	// ID, si se da, es el del evento: emitir otra vez el mismo no repite la entrega en los webhooks que ya la tienen.
	ID      uuid.UUID
	Org     store.Organization
	Project store.Project
	Type    string
	Actor   string
	Data    map[string]any
	// Labels son los nombres de las etiquetas del sujeto (cambio, issue o propuesta), para el filtro por etiqueta de los
	// webhooks. LabelsUnknown dice que no se pudieron leer: el evento se entrega igual, sin filtrar por etiqueta.
	Labels        []string
	LabelsUnknown bool
	// Paths son los archivos del cambio del que avisa el evento, para el filtro por ruta. Vacío (no es un cambio del tronco,
	// nadie filtra o no se pudieron leer): no se filtra.
	Paths []string
}

func (s *Service) envelope(typ string, org store.Organization, p *store.Project, actor string, data map[string]any) Envelope {
	if data == nil {
		data = map[string]any{}
	}
	if hiddenData(data) {
		data["hidden_text"] = true
	}
	e := Envelope{ID: uuid.NewString(), Type: typ, CreatedAt: s.now().UTC(), Org: org.Slug, Actor: actor, Data: data}
	if p != nil {
		e.Project = &ProjectRef{Slug: p.Slug, Name: p.Name, URL: s.baseURL + "/" + org.Slug + "/" + p.Slug}
	}
	return e
}

// ProjectURL arma la dirección de una página del proyecto.
func (s *Service) ProjectURL(org store.Organization, p store.Project, path string) string {
	return s.baseURL + "/" + org.Slug + "/" + p.Slug + path
}

// Emit crea una entrega por cada webhook que recibe el evento y las encola. Nunca falla hacia quien emite: un problema se
// anota en el registro del servidor (un webhook roto no debe tumbar un land ni un comentario).
func (s *Service) Emit(ctx context.Context, ev Event) {
	// Lo que se avisa ya pasó: apagar no puede dejar una entrega sin anotar o anotada y sin encolar.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	p, err := s.pending(ev)
	if err == nil {
		err = s.RegisterPending(ctx, p)
	}
	if err == nil {
		return
	}
	slog.Warn("webhooks: no se pudo emitir", "tipo", ev.Type, "proyecto", ev.Project.Slug, "error", err)
	// Lo que no se pudo registrar se reintenta en la cola; los webhooks que ya tienen su entrega no la repiten.
	if d, ok := s.enq.(Deferrer); ok && p.Payload != nil {
		if err := d.Defer(ctx, p); err != nil {
			slog.Error("webhooks: el evento se pierde, tampoco se pudo encolar", "tipo", ev.Type, "proyecto", ev.Project.Slug, "error", err)
		}
	}
}

// Record registra las entregas de un evento dentro de la transacción que lleve ctx, y dice si algo falló.
func (s *Service) Record(ctx context.Context, ev Event) error {
	p, err := s.pending(ev)
	if err != nil {
		return err
	}
	return s.RegisterPending(ctx, p)
}

// Atomic lo implementa la cola que puede meter el trabajo en la misma transacción que la entrega.
type Atomic interface {
	Atomically(ctx context.Context, fn func(context.Context) error) error
}

// insertAndEnqueue guarda una entrega y su trabajo a la vez. Lo que aun así quede sin trabajo lo repone jobs (huerfanos.go).
func (s *Service) insertAndEnqueue(ctx context.Context, params store.InsertDeliveryParams) (store.WebhookDelivery, error) {
	var d store.WebhookDelivery
	save := func(ctx context.Context) error {
		var err error
		if d, err = s.q.InsertDelivery(ctx, params); err != nil {
			return err
		}
		s.enqueue(ctx, d.WebhookID, d.ID)
		return nil
	}
	if a, ok := s.enq.(Atomic); ok && !s.Inline {
		err := a.Atomically(ctx, save)
		return d, err
	}
	err := save(ctx)
	return d, err
}

// Pending es un evento ya armado cuyas entregas faltan por registrar.
type Pending struct {
	OrgID         uuid.UUID       `json:"org_id"`
	ProjectID     uuid.UUID       `json:"project_id"`
	EventID       uuid.UUID       `json:"event_id"`
	Type          string          `json:"type"`
	Payload       json.RawMessage `json:"payload"`
	At            time.Time       `json:"at"`
	Labels        []string        `json:"labels,omitempty"`
	LabelsUnknown bool            `json:"labels_unknown,omitempty"`
	Paths         []string        `json:"paths,omitempty"`
}

// Deferrer es la cola que sabe reintentar el registro de un evento. La implementa jobs.
type Deferrer interface {
	Defer(ctx context.Context, p Pending) error
}

func (s *Service) pending(ev Event) (Pending, error) {
	env := s.envelope(ev.Type, ev.Org, &ev.Project, ev.Actor, ev.Data)
	if ev.ID != uuid.Nil {
		env.ID = ev.ID.String()
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return Pending{}, err
	}
	return Pending{OrgID: ev.Org.ID, ProjectID: ev.Project.ID, EventID: uuid.MustParse(env.ID), Type: ev.Type, Payload: raw,
		At: env.CreatedAt, Labels: ev.Labels, LabelsUnknown: ev.LabelsUnknown, Paths: ev.Paths}, nil
}

// RegisterPending crea la entrega de cada webhook que recibe el evento y aún no la tiene, y las encola.
func (s *Service) RegisterPending(ctx context.Context, p Pending) error {
	hooks, err := s.q.ListWebhooksForEvent(ctx, store.ListWebhooksForEventParams{OrgID: p.OrgID, ProjectID: &p.ProjectID})
	if err != nil || len(hooks) == 0 {
		return err
	}
	// Un comentario borrado, oculto o editado mientras el registro esperaba no viaja.
	late := store.WebhookDelivery{EventType: p.Type, Payload: p.Payload, CreatedAt: pgtype.Timestamptz{Time: p.At, Valid: true}, ProjectID: &p.ProjectID}
	if err := s.withdraw(ctx, &late); err != nil {
		return err
	}
	var failed []error // el fallo de un webhook no deja sin el evento a los demás
	for _, h := range hooks {
		if !Matches(h.Events, p.Type) {
			continue
		}
		if labelable(p.Type) && !p.LabelsUnknown && !labelsMatch(h.Labels, p.Labels) {
			continue
		}
		if !PathsMatch(h.Paths, p.Paths) {
			continue
		}
		if !TrunksMatch(h.Trunks, p.Type, late.Payload) {
			continue
		}
		if ok, err := s.passes(ctx, h, &p.ProjectID, p.Type); err != nil {
			failed = append(failed, fmt.Errorf("webhook %s: %w", h.ID, err))
			continue
		} else if !ok {
			continue
		}
		if done, err := s.q.DeliveryExists(ctx, store.DeliveryExistsParams{WebhookID: h.ID, EventID: p.EventID}); err != nil {
			failed = append(failed, fmt.Errorf("webhook %s: %w", h.ID, err))
			continue
		} else if done {
			continue
		}
		if _, err := s.insertAndEnqueue(ctx, store.InsertDeliveryParams{WebhookID: h.ID, EventID: p.EventID, EventType: p.Type, Payload: late.Payload, ProjectID: &p.ProjectID}); err != nil {
			failed = append(failed, fmt.Errorf("webhook %s: %w", h.ID, err))
		}
	}
	return errors.Join(failed...)
}

func (s *Service) dispatch(ctx context.Context, id uuid.UUID, priority int) {
	switch {
	case s.Inline:
		_, _ = s.Deliver(ctx, id, 1, MaxAttempts)
	case s.enq != nil:
		if err := s.enq.Enqueue(ctx, id, priority); err != nil {
			slog.Warn("webhooks: no se pudo encolar la entrega", "entrega", id, "error", err)
		}
	default:
		slog.Warn("webhooks: sin cola de trabajos, la entrega queda pendiente", "entrega", id)
	}
}

// HistoryDays es cuántos días se guarda el historial de entregas en esta instalación.
func (s *Service) HistoryDays(ctx context.Context) (int, error) {
	return retencion.Valor(ctx, s.q, retencion.Webhooks, s.now())
}

// Purge borra las entregas más viejas que su plazo (internal/retencion), por tandas hasta que no queden.
func (s *Service) Purge(ctx context.Context) (int64, error) {
	days, err := s.HistoryDays(ctx)
	if err != nil {
		return 0, err
	}
	before := pgtype.Timestamptz{Time: s.now().AddDate(0, 0, -days), Valid: true}
	var total int64
	for {
		n, err := s.q.PurgeDeliveries(ctx, before)
		total += n
		if err != nil || n == 0 {
			return total, err
		}
	}
}

// ---- cifrado del secreto ----

// aad ata el secreto cifrado a su uso: no se abre como otro secreto de la base.
const secretAAD = "webhook-secret"

func seal(master []byte, plain string) ([]byte, error) {
	return secretbox.Seal(master, secretAAD, []byte(plain))
}

func open(master, sealed []byte) (string, error) {
	b, err := secretbox.Open(master, secretAAD, sealed)
	return string(b), err
}

// ValidURL dice si una dirección sirve como destino con la política de esta instalación.
func (s *Service) ValidURL(raw string) error { return s.client.checkURL(raw) }
