package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/netguard"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

// Cabeceras de cada entrega.
const (
	HeaderEvent     = "Jighub-Event"
	HeaderDelivery  = "Jighub-Delivery"
	HeaderEventID   = "Jighub-Event-Id"
	HeaderSignature = "Jighub-Signature"
)

// Sign firma un cuerpo: `t=<segundos>,v1=<hex>` con v1 = HMAC-SHA256(secreto, "<t>.<cuerpo>"). La marca de tiempo va dentro
// de lo firmado, así quien reciba puede rechazar entregas viejas (repetición).
func Sign(secret string, at time.Time, body []byte) string {
	t := strconv.FormatInt(at.Unix(), 10)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(t))
	m.Write([]byte("."))
	m.Write(body)
	return "t=" + t + ",v1=" + hex.EncodeToString(m.Sum(nil))
}

// signature es la cabecera de una entrega. Recién rotado el secreto lleva dos firmas v1, la del nuevo y la del anterior: Verify
// y los SDK aceptan cualquiera.
func (s *Service) signature(w store.Webhook, secret string, body []byte) string {
	at := s.now()
	header := Sign(secret, at, body)
	if len(w.PreviousSecretSealed) == 0 || !w.PreviousSecretUntil.Valid || !at.Before(w.PreviousSecretUntil.Time) {
		return header
	}
	previous, err := open(s.master, w.PreviousSecretSealed)
	if err != nil {
		return header
	}
	_, v1, _ := strings.Cut(Sign(previous, at, body), ",")
	return header + "," + v1
}

// Verify comprueba la cabecera de firma de una entrega recibida. `tolerance` es lo más viejo que se acepta (5 minutos es lo
// habitual); 0 no comprueba la hora. Quien recibe webhooks de jighub puede copiar esta función.
func Verify(secret, header string, body []byte, now time.Time, tolerance time.Duration) error {
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(sigs) == 0 {
		return errors.New("firma mal formada")
	}
	at := time.Unix(sec, 0)
	if tolerance > 0 {
		if d := now.Sub(at); d > tolerance || d < -tolerance {
			return errors.New("la marca de tiempo está fuera de la tolerancia") // idioma: no
		}
	}
	want := Sign(secret, at, body)
	_, wantSig, _ := strings.Cut(want, ",v1=")
	for _, s := range sigs {
		if hmac.Equal([]byte(s), []byte(wantSig)) {
			return nil
		}
	}
	return errors.New("la firma no coincide") // idioma: no
}

// Backoff es la espera antes del reintento que sigue a `failed` intentos fallidos: 30 s, 2 min, 8 min, 32 min, 2 h 8 min…
// con tope de 6 horas.
func Backoff(failed int) time.Duration {
	if failed < 1 {
		failed = 1
	}
	d := 30 * time.Second
	for i := 1; i < failed; i++ {
		d *= 4
		if d > 6*time.Hour {
			return 6 * time.Hour
		}
	}
	return d
}

// nextWait es cuánto esperar tras fallar el intento `attempt` de `tries`, habiendo esperado ya `spent`: su escalón, o lo que
// pidió el destino (`asked`) si es más, hasta el escalón más largo. La vida de la entrega, la suma de los escalones, no se
// alarga: lo esperado de más se descuenta de las esperas que siguen, así que ningún intento sale antes que sin pedirlo. Cero:
// ya no queda plazo para otro.
func nextWait(spent time.Duration, attempt, tries int, asked time.Duration) time.Duration {
	var life time.Duration
	for i := 1; i < tries; i++ {
		life += Backoff(i)
	}
	wait := min(max(Backoff(attempt), min(asked, Backoff(tries-1))), life-spent)
	if wait < Backoff(1) {
		return 0
	}
	return wait
}

// paced es un intento tal como se guarda: con los segundos que se esperan tras él cuando no son los de su escalón.
type paced struct {
	Attempt
	Wait int `json:"wait,omitempty"`
}

// waited es lo que se espera entre el primer intento y el que sigue al número `attempts`.
func waited(log []paced, attempts int) (total, last time.Duration) {
	for n := 1; n <= attempts; n++ {
		last = Backoff(n)
		for _, a := range log {
			if a.N == n && a.Wait > 0 {
				last = time.Duration(a.Wait) * time.Second
			}
		}
		total += last
	}
	return total, last
}

// retryAfter es lo que pide la cabecera Retry-After, en segundos o como fecha HTTP. Cero si falta, ya pasó o no se entiende.
func retryAfter(header string, now time.Time) time.Duration {
	header = strings.TrimSpace(header)
	if n, err := strconv.ParseUint(header, 10, 64); err == nil {
		return time.Duration(min(n, 1<<30)) * time.Second
	}
	if at, err := http.ParseTime(header); err == nil {
		return (max(at.Sub(now), 0) + time.Second - 1).Truncate(time.Second)
	}
	return 0
}

// deliverClient es el cliente HTTP de las entregas: el común de salida (netguard), sin seguir redirecciones.
type deliverClient struct {
	http         *http.Client
	allowPrivate bool
}

func newClient(allowPrivate bool) *deliverClient {
	return &deliverClient{allowPrivate: allowPrivate, http: netguard.NewClient(netguard.Options{AllowPrivate: allowPrivate, Timeout: requestTimeout})}
}

func (c *deliverClient) checkURL(raw string) error {
	if len(raw) > 2048 {
		return errors.New("demasiado larga")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return errors.New("dirección inválida") // idioma: no
	}
	if u.Scheme != "https" && !(c.allowPrivate && u.Scheme == "http") {
		return errors.New("debe ser https")
	}
	if !c.allowPrivate {
		h := u.Hostname()
		if ip := net.ParseIP(h); ip != nil && netguard.Internal(ip) {
			return errors.New("red privada")
		}
		if netguard.LocalName(h) {
			return errors.New("nombre local")
		}
	}
	return nil
}

// Result dice qué pasó con un intento.
type Result struct {
	Delivered bool
	Retry     bool // volver a intentar más tarde
	Status    int
	Err       string
	After     time.Duration // espera hasta el reintento cuando no es la de su escalón (nextWait); cero: la del escalón
}

// Deliver hace un intento de entrega. `attempt` es el número de este intento (desde 1) y `tries` el último permitido. Cuando el
// intento falla y no quedan más, cuenta el fallo del webhook y lo pausa al llegar a MaxFailures.
func (s *Service) Deliver(ctx context.Context, id uuid.UUID, attempt, tries int) (Result, error) {
	d, err := s.q.GetDelivery(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, nil
	} else if err != nil {
		return Result{Retry: true}, err
	}
	if d.State == "delivered" {
		return Result{Delivered: true}, nil
	}
	w, err := s.q.GetWebhook(ctx, d.WebhookID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Result{}, nil
	} else if err != nil {
		return Result{Retry: true}, err
	}
	// Un reenvío manual sale aunque el webhook esté pausado; lo automático no.
	if d.RedeliveryOf == nil && d.EventType != Ping && (!w.Active || w.PausedAt.Valid) {
		// No hubo intento que anotar: lo que contestó el receptor antes, y su código, se quedan.
		if err := s.q.FailDelivery(ctx, store.FailDeliveryParams{ID: d.ID, Error: "el webhook estaba pausado"}); err != nil { // idioma: no
			return Result{Retry: true}, err
		}
		return Result{}, nil
	}
	// El agente que creó o redirigió el webhook pudo perder el acceso, o el proyecto volverse privado, mientras esto esperaba.
	if ok, err := s.passes(ctx, w, d.ProjectID, d.EventType); err != nil {
		return Result{Retry: true}, err
	} else if !ok {
		s.record(ctx, d.ID, "failed", 0, errAgentBlind, "", 0, attempt)
		return Result{}, nil
	}
	// El parte diario pudo apagarse, o quien lo puso dejar de poder, mientras esperaba (diario.go).
	if d.EventType == DailyReport && d.RedeliveryOf == nil {
		may := false
		if w.DailyHour != nil && w.DailyBy != nil && d.ProjectID != nil {
			if _, _, may, err = s.mayReport(ctx, *w.DailyBy, *d.ProjectID); err != nil {
				return Result{Retry: true}, err
			}
			if !may {
				if err := s.dailyOff(ctx, w.ID); err != nil {
					return Result{Retry: true}, err
				}
			}
		}
		if !may {
			s.record(ctx, d.ID, "failed", 0, "el parte diario está apagado", "", 0, attempt) // idioma: no
			return Result{}, nil
		}
	}
	// Lo que causó una cuenta apartada (web/cuarentena.go) y esperaba en la cola no sale.
	var sent Envelope
	if json.Unmarshal(d.Payload, &sent) == nil && sent.Actor != "" {
		u, err := s.q.GetUserByHandle(ctx, sent.Actor)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Result{Retry: true}, err
		}
		if err == nil && u.QuarantinedAt.Valid {
			s.record(ctx, d.ID, "failed", 0, "la cuenta que lo causó está apartada", "", 0, attempt) // idioma: no
			return Result{}, nil
		}
	}
	// Ni lo que causó otra persona y la nombra.
	named, err := s.q.NamesQuarantinedAccount(ctx, string(d.Payload))
	if err != nil {
		return Result{Retry: true}, err
	}
	if named {
		s.record(ctx, d.ID, "failed", 0, "nombra una cuenta apartada", "", 0, attempt) // idioma: no
		return Result{}, nil
	}
	if err := s.withdraw(ctx, &d); err != nil { // reintentos y reenvíos: el comentario pudo borrarse después
		return Result{Retry: true}, err
	}
	body, err := s.body(w, d)
	if err != nil {
		slog.Warn("webhooks: no se pudo preparar el cuerpo", "entrega", d.ID, "error", err) // el detalle, solo aquí
		msg := "no se pudo preparar el mensaje para este formato"                           // idioma: no
		if errors.Is(err, ErrTemplateBodySize) {
			msg = err.Error() // texto fijo: no lleva nada del evento
		}
		s.record(ctx, d.ID, "failed", 0, msg, "", 0, attempt)
		return Result{}, nil
	}
	sec, err := open(s.master, w.SecretSealed)
	if err != nil {
		s.record(ctx, d.ID, "failed", 0, "no se pudo leer el secreto", "", 0, attempt) // idioma: no
		return Result{}, nil
	}
	// En la base la dirección solo está cifrada: desde aquí w.Url la lleva en claro, en memoria.
	if w = s.opened(w); w.Url == "" {
		s.record(ctx, d.ID, "failed", 0, "no se pudo leer la dirección", "", 0, attempt) // idioma: no
		return Result{}, nil
	}
	address, token, err := s.sendTo(w)
	if err != nil {
		s.record(ctx, d.ID, "failed", 0, "no se pudo leer el token del bot", "", 0, attempt) // idioma: no
		return Result{}, nil
	}
	if err := s.client.checkURL(address); err != nil {
		s.record(ctx, d.ID, "failed", 0, "la dirección ya no es válida: "+err.Error(), "", 0, attempt) // idioma: no
		s.fail(ctx, w, pausedAddressMsg, "", true)
		return Result{}, nil
	}

	switch over, err := s.overDay(ctx, w.ID); {
	case err != nil:
		return Result{Retry: true}, err
	case over != "": // no es fallo del destino: no cuenta para pausar el webhook
		s.record(ctx, d.ID, "failed", 0, over, "", 0, attempt)
		return Result{Err: over}, nil
	}

	start := time.Now()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "jighub-webhooks/1")
	req.Header.Set(HeaderEvent, d.EventType)
	req.Header.Set(HeaderDelivery, d.ID.String())
	req.Header.Set(HeaderEventID, d.EventID.String())
	req.Header.Set(HeaderSignature, s.signature(w, sec, body))
	resp, err := s.client.http.Do(req)
	ms := int(time.Since(start).Milliseconds())
	if err != nil {
		msg := cleanErr(err)
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // sin la dirección, que puede llevar un secreto en la ruta
		}
		slog.Info("webhooks: la entrega no salió", "entrega", d.ID, "error", scrub(err.Error(), address, token))
		s.keepHeaders(ctx, d.ID, Headers{Request: sentWith(req.Header, len(body))})
		return s.afterFailure(ctx, w, d, attempt, tries, 0, msg, "", ms, 0), nil
	}
	defer resp.Body.Close()
	var previous string
	if len(w.PreviousSecretSealed) > 0 {
		previous, _ = open(s.master, w.PreviousSecretSealed)
	}
	s.keepHeaders(ctx, d.ID, Headers{Request: sentWith(req.Header, len(body)), Response: replyHeaders(resp.Header, address, token, sec, previous)})
	// Se lee de más para que el corte no deje media dirección sin tapar.
	excerpt, _ := io.ReadAll(io.LimitReader(resp.Body, int64(excerptMaxBytes+3*len(address))))
	var after time.Duration
	if w.Format == FormatTelegram { // solo su explicación: la respuesta repite el mensaje y los datos del chat
		var said string
		said, after = telegramReply(excerpt)
		excerpt = []byte(said)
	}
	ex := scrub(string(excerpt), address, token)
	if len(ex) > excerptMaxBytes {
		ex = ex[:excerptMaxBytes]
	}
	ex = strings.ToValidUTF8(strings.TrimSpace(ex), "")
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		s.record(ctx, d.ID, "delivered", resp.StatusCode, "", ex, ms, attempt)
		_ = s.q.ResetWebhookFailures(ctx, w.ID)
		return Result{Delivered: true, Status: resp.StatusCode}, nil
	}
	msg := "respondió " + strconv.Itoa(resp.StatusCode) // idioma: no
	if resp.StatusCode == http.StatusGone {
		s.record(ctx, d.ID, "failed", resp.StatusCode, msg, ex, ms, attempt)
		s.fail(ctx, w, pausedGoneMsg, "", true)
		return Result{Status: resp.StatusCode, Err: msg}, nil
	}
	var asked time.Duration
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		asked = max(after, retryAfter(resp.Header.Get("Retry-After"), s.now()))
	}
	return s.afterFailure(ctx, w, d, attempt, tries, resp.StatusCode, msg, ex, ms, asked), nil
}

func (s *Service) afterFailure(ctx context.Context, w store.Webhook, d store.WebhookDelivery, attempt, tries, status int, msg, excerpt string, ms int, asked time.Duration) Result {
	var wait, other time.Duration // other: la espera, si no es la del escalón
	if attempt < tries {
		var log []paced
		_ = json.Unmarshal(d.AttemptLog, &log)
		spent, _ := waited(log, attempt-1)
		if wait = nextWait(spent, attempt, tries, asked); wait != Backoff(attempt) {
			other = wait
		}
	}
	last := wait == 0
	state := "pending"
	if last {
		state = "failed"
	}
	s.recordWait(ctx, d.ID, state, status, msg, excerpt, ms, attempt, other)
	if last {
		s.fail(ctx, w, "", msg, false)
	}
	return Result{Retry: !last, Status: status, Err: msg, After: other}
}

// fail cuenta una entrega agotada y pausa el webhook al llegar al tope (o de inmediato con `now`). Sin reason, el motivo
// dice cuántas fueron y la causa de esta, `last`.
func (s *Service) fail(ctx context.Context, w store.Webhook, reason, last string, now bool) {
	n, err := s.q.BumpWebhookFailures(ctx, w.ID)
	if err != nil {
		return
	}
	if now || int(n) >= MaxFailures {
		if reason == "" {
			reason = pauseText(int(n), last)
		}
		// Varias entregas pueden agotarse a la vez: avisa solo quien de verdad lo pausó.
		if paused, err := s.q.PauseWebhook(ctx, store.PauseWebhookParams{ID: w.ID, PausedReason: reason}); err == nil && paused > 0 {
			slog.Warn("webhooks: pausado por fallos", "webhook", w.ID, "motivo", reason)
			s.tellPaused(ctx, w, n, reason)
		}
	}
}

func (s *Service) record(ctx context.Context, id uuid.UUID, state string, status int, errMsg, excerpt string, ms, attempt int) {
	s.recordWait(ctx, id, state, status, errMsg, excerpt, ms, attempt, 0)
}

func (s *Service) recordWait(ctx context.Context, id uuid.UUID, state string, status int, errMsg, excerpt string, ms, attempt int, wait time.Duration) {
	entry, _ := json.Marshal([]paced{{Attempt: Attempt{N: attempt, At: s.now().UTC(), Status: status, Ms: ms, Error: errMsg}, Wait: int(wait / time.Second)}})
	p := store.RecordDeliveryAttemptParams{ID: id, State: state, Error: errMsg, ResponseExcerpt: excerpt, Entry: entry}
	if status > 0 {
		v := int32(status)
		p.StatusCode = &v
	}
	m := int32(ms)
	p.DurationMs = &m
	if err := s.q.RecordDeliveryAttempt(ctx, p); err != nil {
		slog.Warn("webhooks: no se pudo anotar el intento", "entrega", id, "error", err)
	}
}

// Lo que ve la persona cuando la petición no sale. Son textos fijos: el error de red lleva direcciones internas y del
// resolutor. Un nombre que no existe y uno que apunta a una red interna se dicen igual. Se guardan en español; Explain los
// pone en el idioma de quien lee.
var (
	errAddress = textos.WebhookCausaDireccion.En(idioma.ES)
	errTimeout = textos.WebhookCausaPlazo.En(idioma.ES)
	errTLS     = textos.WebhookCausaTLS.En(idioma.ES)
	errConnect = textos.WebhookCausaConexion.En(idioma.ES)
	errCut     = textos.WebhookCausaCorte.En(idioma.ES)
	errOther   = textos.WebhookCausaOtra.En(idioma.ES)
)

func cleanErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var dns *net.DNSError
	var slow net.Error
	var cert *tls.CertificateVerificationError
	var op *net.OpError
	switch m := err.Error(); { // el texto solo sirve para clasificar
	case errors.Is(err, netguard.ErrBlocked), errors.As(err, &dns):
		return errAddress
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &slow) && slow.Timeout():
		return errTimeout
	case errors.As(err, &cert), strings.Contains(m, "tls:"), strings.Contains(m, "x509:"), strings.Contains(m, "HTTP response to HTTPS client"):
		return tlsCause(err)
	case errors.As(err, &op) && op.Op == "dial":
		return errConnect
	case errors.As(err, &op), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return errCut
	}
	return errOther
}

// body arma lo que se envía según el formato del webhook. Es el único camino de salida de una entrega, también de las guardadas que
// se reenvían: aquí se tapa lo que parezca una clave, antes de dar formato (y de recortar).
func (s *Service) body(w store.Webhook, d store.WebhookDelivery) ([]byte, error) {
	d.Payload = tapado.JSON(d.Payload)
	if w.Format == "json" { // la plantilla es solo de este formato
		if w.BodyTemplate == "" {
			return d.Payload, nil
		}
		return RenderTemplate(w.BodyTemplate, d.Payload)
	}
	var env Envelope
	if err := json.Unmarshal(d.Payload, &env); err != nil {
		return nil, err
	}
	switch w.Format {
	case "slack":
		return SlackBody(env), nil
	case "discord":
		return DiscordBody(env), nil
	case "teams":
		return TeamsBody(env), nil
	case FormatTelegram:
		return TelegramBody(env, w.TelegramChat), nil
	}
	return nil, fmt.Errorf("formato desconocido %q", w.Format)
}
