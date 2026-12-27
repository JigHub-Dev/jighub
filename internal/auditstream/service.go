// Package auditstream manda la auditoría, de forma continua, al sistema de seguridad de una empresa: por HTTPS firmado
// (JSON por líneas, HEC de Splunk o intake de Datadog) o a un cubo S3 (docs/diseno/auditoria-continua.md).
//
// Lo pendiente de cada destino está en audit_stream_queue, que llena un disparador dentro de la transacción que escribe
// cada evento. De la cola solo sale lo que el receptor confirmó.
//
// Quien llama autoriza (dueño de la organización o administración de la instalación); el paquete comprueba además que el
// destino sea del ámbito pedido y que cada evento sea de la organización del destino.
package auditstream

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/netguard"
	"jighub/internal/rls"
	"jighub/internal/secret"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/webhooks"
)

// Topes.
const (
	// MaxPerScope es cuántos destinos admite una organización, y la instalación.
	MaxPerScope = 3
	// BatchSize y MaxBody acotan una petición; maxBatchesPerRun, lo que un trabajo manda antes de ceder el sitio.
	BatchSize        = 200
	MaxBody          = 4 << 20
	maxBatchesPerRun = 25
	// PauseAfter es cuánto puede llevar fallando un destino antes de pausarse.
	PauseAfter = 24 * time.Hour
	// TestsPerMinute son las pruebas por destino y minuto.
	TestsPerMinute = 5
	// MaxQueued es cuánto puede tener pendiente un destino. Por encima se descarta lo más antiguo, a la vista.
	MaxQueued = 50_000
	// dropNoticeQuiet es cuánto sin descartar hace falta para que volver a descartar se avise otra vez.
	dropNoticeQuiet = 24 * time.Hour
	// sweepEvery es cada cuánto se barre lo que quedó de destinos quitados.
	sweepEvery = time.Hour
	// sendBudget es hasta cuándo un trabajo empieza lotes: con la petición en curso no ocupa su puesto más de unos 30 s.
	sendBudget = 20 * time.Second
)

// Clases de destino y formatos.
const (
	KindHTTPS = "https"
	KindS3    = "s3"

	FormatJSONL   = "jsonl"
	FormatSplunk  = "splunk"
	FormatDatadog = "datadog"
)

// Acciones de auditoría.
const (
	ActionCreated = "audit_stream.created"
	ActionUpdated = "audit_stream.updated"
	ActionSecret  = "audit_stream.secret_rotated"
	ActionOn      = "audit_stream.enabled"
	ActionOff     = "audit_stream.disabled"
	ActionResumed = "audit_stream.resumed"
	ActionPaused  = "audit_stream.paused"
	ActionTested  = "audit_stream.tested"
	ActionDeleted = "audit_stream.deleted"
	ActionDropped = "audit_stream.dropped"

	resourceKind = "audit_stream"
	signPrefix   = "audsec_"
)

// Scope es de quién son los destinos: una organización, o la instalación (Org nil).
type Scope struct{ Org uuid.UUID }

func scopeOf(org *uuid.UUID) Scope {
	if org == nil {
		return Scope{}
	}
	return Scope{Org: *org}
}

func (sc Scope) org() *uuid.UUID {
	if sc.Org == uuid.Nil {
		return nil
	}
	id := sc.Org
	return &id
}

func (sc Scope) owns(org *uuid.UUID) bool {
	if sc.Org == uuid.Nil {
		return org == nil
	}
	return org != nil && *org == sc.Org
}

// pin fija el contexto de RLS de ese ámbito: el de la organización, o mantenimiento para la instalación. Se fija
// siempre aquí: con un contexto equivocado un evento parecería no existir.
func (sc Scope) pin(ctx context.Context) context.Context {
	if sc.Org == uuid.Nil {
		return rls.Maintenance(ctx, "auditoría: destinos de la instalación") // idioma: no
	}
	return rls.WithOrg(ctx, sc.Org)
}

// Retention dice desde cuándo deja el plan consultar la auditoría (quota.Service).
type Retention interface {
	AuditSince(ctx context.Context, org uuid.UUID, now time.Time) (time.Time, error)
}

// Config son los ajustes de despliegue.
type Config struct {
	// MasterKey cifra las claves en la base (32 bytes).
	MasterKey []byte
	BaseURL   string
	// AllowPrivate permite destinos http y de red privada, como en los webhooks.
	AllowPrivate bool
}

// Service son las operaciones sobre los destinos y el envío.
type Service struct {
	q            store.Querier
	retention    Retention
	master       []byte
	host         string
	allowPrivate bool
	client       *http.Client
	// Now es el reloj, QueueCap el máximo de la cola y Budget el tiempo de un trabajo de envío (las pruebas los cambian).
	Now      func() time.Time
	QueueCap int32
	Budget   time.Duration

	swept atomic.Int64 // cuándo fue el último barrido, en segundos Unix
}

// New crea el servicio.
func New(q store.Querier, retention Retention, cfg Config) *Service {
	s := &Service{q: q, retention: retention, master: cfg.MasterKey, allowPrivate: cfg.AllowPrivate, Now: time.Now, QueueCap: MaxQueued, Budget: sendBudget,
		client: netguard.NewClient(netguard.Options{AllowPrivate: cfg.AllowPrivate, Timeout: webhooks.RequestTimeout}), host: "jighub"}
	if u, err := url.Parse(cfg.BaseURL); err == nil && u.Host != "" {
		s.host = u.Host
	}
	return s
}

// Stream es un destino tal como lo ven las capas de arriba: sin claves.
type Stream struct {
	ID                       uuid.UUID
	Org                      *uuid.UUID
	Kind, Format, Name, URL  string
	Bucket, Region, Prefix   string
	AccessKeyID              string
	HasToken, Active         bool
	PausedAt                 *time.Time
	PausedReason             string
	CreatedAt                time.Time
	LastSentAt, LastEventAt  *time.Time
	Sent                     int64
	LastError                string
	LastErrorAt              *time.Time
	FailingSince             *time.Time
	NextAttemptAt            *time.Time
	Failures                 int
	Skipped                  int64
	SkippedAt, SkippedBefore *time.Time
	Dropped                  int64 // descartados por pasar del máximo pendiente; se recuperan con la exportación
	DroppedFrom, DroppedTo   *time.Time
	Pending                  int64
	OldestPending            *time.Time
}

// Estados de un destino.
const (
	StateSending = "sending"
	StateFailing = "failing"
	StatePaused  = "paused"
	StateOff     = "off"
)

// State resume en qué está el destino.
func (s Stream) State() string {
	switch {
	case s.PausedAt != nil:
		return StatePaused
	case !s.Active:
		return StateOff
	case s.Failures > 0:
		return StateFailing
	}
	return StateSending
}

// Lag es cuánto lleva esperando lo más antiguo sin enviar; cero si no hay nada pendiente.
func (s Stream) Lag(now time.Time) time.Duration {
	if s.OldestPending == nil || now.Before(*s.OldestPending) {
		return 0
	}
	return now.Sub(*s.OldestPending)
}

func timeOf(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func streamOf(r store.AuditStream) Stream {
	return Stream{ID: r.ID, Org: r.OrgID, Kind: r.Kind, Format: r.Format, Name: r.Name, URL: r.Url, Bucket: r.Bucket, Region: r.Region, Prefix: r.Prefix,
		AccessKeyID: r.AccessKeyID, HasToken: len(r.TokenSealed) > 0, Active: r.Active, PausedAt: timeOf(r.PausedAt), PausedReason: r.PausedReason,
		CreatedAt: r.CreatedAt.Time, LastSentAt: timeOf(r.LastSentAt), LastEventAt: timeOf(r.LastEventAt), Sent: r.Sent, LastError: r.LastError,
		LastErrorAt: timeOf(r.LastErrorAt), FailingSince: timeOf(r.FailingSince), NextAttemptAt: timeOf(r.NextAttemptAt), Failures: int(r.Failures),
		Skipped: r.Skipped, SkippedAt: timeOf(r.SkippedAt), SkippedBefore: timeOf(r.SkippedBefore),
		Dropped: r.Dropped, DroppedFrom: timeOf(r.DroppedFrom), DroppedTo: timeOf(r.DroppedTo)}
}

func (s *Service) withPending(ctx context.Context, st Stream) (Stream, error) {
	p, err := s.q.AuditStreamPending(ctx, st.ID)
	if err != nil {
		return st, err
	}
	st.Pending, st.OldestPending = p.Pending, timeOf(p.Oldest)
	return st, nil
}

// List son los destinos del ámbito, con lo pendiente de cada uno.
func (s *Service) List(ctx context.Context, sc Scope) ([]Stream, error) {
	ctx = sc.pin(ctx)
	rows, err := s.q.ListAuditStreams(ctx, sc.org())
	if err != nil {
		return nil, err
	}
	out := make([]Stream, 0, len(rows))
	for _, r := range rows {
		if !sc.owns(r.OrgID) {
			continue
		}
		st, err := s.withPending(ctx, streamOf(r))
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

var errNotFound = negar(accounts.KindNotFound, textos.ProyectoBaseAAudNoExiste)

// errDestinosLlenos y errDemasiadasPruebas llevan su tope, que es fijo.
var (
	errDestinosLlenos    = conTope(textos.ProyectoBaseAAudMaximo, MaxPerScope)
	errDemasiadasPruebas = conTope(textos.ProyectoBaseAAudPruebasTope, TestsPerMinute)
)

// conTope es t con n ya puesto, en los dos idiomas.
func conTope(t idioma.Con1[int], n int) idioma.Texto {
	en := func(l idioma.Lengua) string { return t.T(idioma.Con(context.Background(), string(l)), n) }
	return idioma.Nuevo(en(idioma.EN), en(idioma.ES))
}

// negar es un rechazo: su mensaje y Error() siguen en español y la web lo enseña traducido.
func negar(kind accounts.Kind, t idioma.Texto) error {
	return textos.ProyectoBaseAConTexto(&accounts.Error{Kind: kind, Msg: t.En(idioma.ES)}, t)
}

// row lee un destino y comprueba que sea del ámbito.
func (s *Service) row(ctx context.Context, sc Scope, id uuid.UUID) (store.AuditStream, error) {
	r, err := s.q.GetAuditStream(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !sc.owns(r.OrgID)) {
		return store.AuditStream{}, errNotFound
	}
	return r, err
}

// Get devuelve un destino del ámbito.
func (s *Service) Get(ctx context.Context, sc Scope, id uuid.UUID) (Stream, error) {
	ctx = sc.pin(ctx)
	r, err := s.row(ctx, sc, id)
	if err != nil {
		return Stream{}, err
	}
	return s.withPending(ctx, streamOf(r))
}

// Input es lo que se pide para crear o cambiar un destino. Las claves vacías al cambiar conservan las guardadas.
type Input struct {
	Kind, Format, Name, URL string
	Bucket, Region, Prefix  string
	AccessKeyID             string
	SecretKey               string // S3: clave secreta
	Token                   string // HTTPS: token del receptor
	DropToken               bool
}

var (
	bucketRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	regionRe    = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	prefixRe    = regexp.MustCompile(`^[A-Za-z0-9._/-]{0,200}$`)
	accessKeyRe = regexp.MustCompile(`^[A-Za-z0-9._+=-]{3,128}$`)
)

func invalid(t idioma.Texto) error { return negar(accounts.KindInvalid, t) }

// printable dice si una clave se puede poner en una cabecera: ASCII visible, sin espacios.
func printable(v string) bool {
	for _, c := range []byte(v) {
		if c <= ' ' || c > '~' {
			return false
		}
	}
	return true
}

func (s *Service) clean(in Input) (Input, error) {
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	in.URL, in.Bucket, in.Region = strings.TrimSpace(in.URL), strings.TrimSpace(in.Bucket), strings.TrimSpace(in.Region)
	in.Prefix, in.AccessKeyID = strings.TrimSpace(in.Prefix), strings.TrimSpace(in.AccessKeyID)
	in.Token, in.SecretKey = strings.TrimSpace(in.Token), strings.TrimSpace(in.SecretKey)
	if n := len([]rune(in.Name)); n < 1 || n > 80 {
		return in, invalid(textos.ProyectoBaseAAudNombre)
	}
	if err := webhooks.CheckURL(in.URL, s.allowPrivate); err != nil {
		return in, invalid(textos.ProyectoBaseAAudDirHTTPS)
	}
	u, err := url.Parse(in.URL)
	if err != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return in, invalid(textos.ProyectoBaseAAudDirSinParams)
	}
	if len(in.Token) > 4096 || !printable(in.Token) || len(in.SecretKey) > 256 || !printable(in.SecretKey) {
		return in, invalid(textos.ProyectoBaseAAudClavesASCII)
	}
	switch in.Kind {
	case KindHTTPS:
		if in.Format != FormatJSONL && in.Format != FormatSplunk && in.Format != FormatDatadog {
			return in, invalid(textos.ProyectoBaseAAudFormato)
		}
		in.Bucket, in.Region, in.Prefix, in.AccessKeyID, in.SecretKey = "", "", "", "", ""
	case KindS3:
		in.Format, in.Token, in.DropToken = FormatJSONL, "", false
		if u.Path != "" && u.Path != "/" {
			return in, invalid(textos.ProyectoBaseAAudPuntoAcceso)
		}
		in.URL = u.Scheme + "://" + u.Host
		if !bucketRe.MatchString(in.Bucket) || strings.Contains(in.Bucket, "..") {
			return in, invalid(textos.ProyectoBaseAAudNombreCubo)
		}
		if in.Region == "" {
			in.Region = "us-east-1"
		}
		if !regionRe.MatchString(in.Region) {
			return in, invalid(textos.ProyectoBaseAAudRegion)
		}
		if !prefixRe.MatchString(in.Prefix) || strings.HasPrefix(in.Prefix, "/") || strings.Contains(in.Prefix, "..") || strings.Contains(in.Prefix, "//") {
			return in, invalid(textos.ProyectoBaseAAudPrefijo)
		}
		if in.Prefix != "" && !strings.HasSuffix(in.Prefix, "/") {
			in.Prefix += "/"
		}
		if !accessKeyRe.MatchString(in.AccessKeyID) {
			return in, invalid(textos.ProyectoBaseAAudIDClave)
		}
	default:
		return in, invalid(textos.ProyectoBaseAAudTipo)
	}
	return in, nil
}

func needsToken(format string) bool { return format == FormatSplunk || format == FormatDatadog }

func aad(id uuid.UUID, what string) string { return "audit-stream:" + id.String() + ":" + what }

func (s *Service) seal(id uuid.UUID, what, v string) ([]byte, error) {
	return secretbox.Seal(s.master, aad(id, what), []byte(v))
}

func (s *Service) open(id uuid.UUID, what string, sealed []byte) (string, error) {
	b, err := secretbox.Open(s.master, aad(id, what), sealed)
	return string(b), err
}

// record anota en la auditoría un cambio de un destino. De la dirección solo la máquina: la ruta puede llevar una clave.
func (s *Service) record(ctx context.Context, r store.AuditStream, action, result string, actor authz.Actor, ip string) {
	host := ""
	if u, err := url.Parse(r.Url); err == nil {
		host = u.Host
	}
	e := audit.Event{OrgID: r.OrgID, Action: action, ResourceKind: resourceKind, ResourceID: r.ID.String(), Result: result, IP: ip,
		Detail: map[string]any{"nombre": r.Name, "tipo": r.Kind, "formato": r.Format, "destino": host}}
	if actor.ID == uuid.Nil {
		e.ActorKind = "system"
	} else {
		e = e.By(actor)
	}
	audit.New(s.q).Log(ctx, e)
}

// Create da de alta un destino. signing es la clave de firma de un destino HTTPS: se enseña una sola vez.
func (s *Service) Create(ctx context.Context, sc Scope, actor authz.Actor, ip string, in Input) (st Stream, signing string, err error) {
	ctx = sc.pin(ctx)
	in, err = s.clean(in)
	if err != nil {
		return st, "", err
	}
	have, err := s.q.ListAuditStreams(ctx, sc.org())
	if err != nil {
		return st, "", err
	}
	full := negar(accounts.KindConflict, errDestinosLlenos)
	if len(have) >= MaxPerScope {
		return st, "", full
	}
	id := uuid.New()
	sec := in.SecretKey
	if in.Kind == KindHTTPS {
		if needsToken(in.Format) && in.Token == "" {
			return st, "", invalid(textos.ProyectoBaseAAudFaltaToken)
		}
		signing = secret.New(signPrefix, 32)
		sec = signing
	} else if sec == "" {
		return st, "", invalid(textos.ProyectoBaseAAudFaltaSecreta)
	}
	p := store.CreateAuditStreamParams{ID: id, OrgID: sc.org(), Kind: in.Kind, Format: in.Format, Name: in.Name, Url: in.URL, Bucket: in.Bucket,
		Region: in.Region, Prefix: in.Prefix, AccessKeyID: in.AccessKeyID, CreatedBy: &actor.ID}
	if p.SecretSealed, err = s.seal(id, "secret", sec); err != nil {
		return st, "", err
	}
	if in.Token != "" {
		if p.TokenSealed, err = s.seal(id, "token", in.Token); err != nil {
			return st, "", err
		}
	}
	// Cada destino ocupa un hueco de 1 a MaxPerScope y la base no admite dos en el mismo: si otra alta se adelanta, se
	// prueba el siguiente libre.
	var r store.AuditStream
	for p.Slot = 1; ; p.Slot++ {
		if p.Slot > MaxPerScope {
			return st, "", full
		}
		r, err = s.q.CreateAuditStream(ctx, p)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return st, "", err
		}
		break
	}
	s.record(ctx, r, ActionCreated, audit.OK, actor, ip)
	s.tellChanged(ctx, r, actor, "creó", "Envía a "+target(r)+".")
	return streamOf(r), signing, nil
}

// Update cambia un destino (no su clase). Si cambia a dónde se envía hay que volver a escribir las claves: una guardada
// no sale nunca hacia una dirección nueva.
func (s *Service) Update(ctx context.Context, sc Scope, id uuid.UUID, actor authz.Actor, ip string, in Input) (Stream, error) {
	ctx = sc.pin(ctx)
	old, err := s.row(ctx, sc, id)
	if err != nil {
		return Stream{}, err
	}
	in.Kind = old.Kind
	in, err = s.clean(in)
	if err != nil {
		return Stream{}, err
	}
	p := store.UpdateAuditStreamParams{ID: id, Format: in.Format, Name: in.Name, Url: in.URL, Bucket: in.Bucket, Region: in.Region, Prefix: in.Prefix,
		AccessKeyID: in.AccessKeyID, SecretSealed: old.SecretSealed, TokenSealed: old.TokenSealed}
	moved := in.URL != old.Url || in.Bucket != old.Bucket
	if old.Kind == KindS3 {
		if in.SecretKey != "" {
			if p.SecretSealed, err = s.seal(id, "secret", in.SecretKey); err != nil {
				return Stream{}, err
			}
		} else if moved || in.AccessKeyID != old.AccessKeyID {
			return Stream{}, invalid(textos.ProyectoBaseAAudOtraVezClave)
		}
	} else {
		switch {
		case in.Token != "":
			if p.TokenSealed, err = s.seal(id, "token", in.Token); err != nil {
				return Stream{}, err
			}
		case in.DropToken:
			p.TokenSealed = nil
		case moved && len(old.TokenSealed) > 0:
			return Stream{}, invalid(textos.ProyectoBaseAAudOtraVezToken)
		}
		if needsToken(in.Format) && len(p.TokenSealed) == 0 {
			return Stream{}, invalid(textos.ProyectoBaseAAudFaltaToken)
		}
	}
	if err := s.q.UpdateAuditStream(ctx, p); err != nil {
		return Stream{}, err
	}
	r, err := s.row(ctx, sc, id)
	if err != nil {
		return Stream{}, err
	}
	s.record(ctx, r, ActionUpdated, audit.OK, actor, ip)
	s.tellChanged(ctx, r, actor, "cambió", "Ahora envía a "+target(r)+".")
	return streamOf(r), nil
}

// Rotate cambia la clave de firma de un destino HTTPS y la devuelve para enseñarla una vez.
func (s *Service) Rotate(ctx context.Context, sc Scope, id uuid.UUID, actor authz.Actor, ip string) (string, error) {
	ctx = sc.pin(ctx)
	r, err := s.row(ctx, sc, id)
	if err != nil {
		return "", err
	}
	if r.Kind != KindHTTPS {
		return "", invalid(textos.ProyectoBaseAAudSinFirmaEnCubos)
	}
	signing := secret.New(signPrefix, 32)
	sealed, err := s.seal(id, "secret", signing)
	if err != nil {
		return "", err
	}
	if err := s.q.SetAuditStreamSecret(ctx, store.SetAuditStreamSecretParams{ID: id, SecretSealed: sealed}); err != nil {
		return "", err
	}
	s.record(ctx, r, ActionSecret, audit.OK, actor, ip)
	s.tellChanged(ctx, r, actor, "cambió la clave de firma de", "El receptor tiene 24 horas para pasar a la nueva.")
	return signing, nil
}

// SetActive apaga o enciende un destino. Apagado sigue guardando lo pendiente.
func (s *Service) SetActive(ctx context.Context, sc Scope, id uuid.UUID, actor authz.Actor, ip string, active bool) error {
	ctx = sc.pin(ctx)
	r, err := s.row(ctx, sc, id)
	if err != nil {
		return err
	}
	if err := s.q.SetAuditStreamActive(ctx, store.SetAuditStreamActiveParams{ID: id, Active: active}); err != nil {
		return err
	}
	action := ActionOff
	if active {
		action = ActionOn
	}
	s.record(ctx, r, action, audit.OK, actor, ip)
	if !active && r.Active {
		s.tellChanged(ctx, r, actor, "apagó", "No se envía nada hasta que se encienda.")
	}
	return nil
}

// Resumed dice con qué se reanudó un destino.
type Resumed struct {
	Pending int64 // eventos que se van a enviar
	// Expired son los que el plan ya no deja consultar, anteriores a Before: no se envían.
	Expired int64
	Before  time.Time
}

// Resume quita la pausa: el envío sigue desde donde quedó.
func (s *Service) Resume(ctx context.Context, sc Scope, id uuid.UUID, actor authz.Actor, ip string) (Resumed, error) {
	ctx = sc.pin(ctx)
	var out Resumed
	r, err := s.row(ctx, sc, id)
	if err != nil {
		return out, err
	}
	if out.Expired, out.Before, err = s.expire(ctx, r); err != nil {
		return out, err
	}
	if err := s.q.ResumeAuditStream(ctx, id); err != nil {
		return out, err
	}
	p, err := s.q.AuditStreamPending(ctx, id)
	if err != nil {
		return out, err
	}
	out.Pending = p.Pending
	s.record(ctx, r, ActionResumed, audit.OK, actor, ip)
	return out, nil
}

// Delete quita un destino y lo que tenía pendiente. La auditoría no se toca.
func (s *Service) Delete(ctx context.Context, sc Scope, id uuid.UUID, actor authz.Actor, ip string) error {
	ctx = sc.pin(ctx)
	r, err := s.row(ctx, sc, id)
	if err != nil {
		return err
	}
	if err := s.q.DeleteAuditStream(ctx, id); err != nil {
		return err
	}
	if err := s.q.DeleteAuditStreamQueue(ctx, id); err != nil {
		return err
	}
	s.record(ctx, r, ActionDeleted, audit.OK, actor, ip)
	s.tellChanged(ctx, r, actor, "quitó", "Ya no se envía a "+target(r)+".")
	return nil
}
