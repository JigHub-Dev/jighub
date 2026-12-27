package auditstream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/secretos"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/webhooks"
)

// Due recorta las colas a su máximo, barre lo que quedó sin destino y devuelve los ámbitos con algo que mandar (nil: la
// instalación). Se reparte un trabajo por ámbito, así que ninguna organización ocupa más de un puesto. Un fallo al barrer o
// al recortar no detiene el reparto: puede devolver ámbitos y error a la vez.
func (s *Service) Due(ctx context.Context) ([]*uuid.UUID, error) {
	ctx = rls.Maintenance(ctx, "auditoría: repartir el envío de todos los destinos") // idioma: no
	var errs []error
	if now := s.Now().Unix(); now-s.swept.Load() >= int64(sweepEvery/time.Second) {
		if _, err := s.q.SweepAuditStreamQueue(ctx); err != nil {
			errs = append(errs, fmt.Errorf("barrer la cola: %w", err)) // idioma: no
		} else {
			s.swept.Store(now)
		}
	}
	errs = append(errs, s.trim(ctx))
	scopes, err := s.q.DueAuditScopes(ctx, ts(s.Now()))
	return scopes, errors.Join(append(errs, err)...)
}

// trim recorta la cola de cada destino, parado o no, a su máximo. Se hace aquí y no en el disparador: así escribir
// auditoría no cuenta nada y cuesta lo mismo con un destino parado que con uno al día. Entre dos pasadas la cola puede
// pasarse en lo que haya llegado. El fallo de una cola no deja las demás sin recortar.
func (s *Service) trim(ctx context.Context) error {
	all, err := s.q.ListAllAuditStreams(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range all {
		if err := s.trimStream(ctx, r); err != nil {
			errs = append(errs, fmt.Errorf("recortar la cola del destino %s: %w", r.ID, err)) // idioma: no
		}
	}
	return errors.Join(errs...)
}

// trimStream recorta la cola de un destino. La primera vez que descarta queda en la auditoría y avisa.
func (s *Service) trimStream(ctx context.Context, r store.AuditStream) error {
	now := s.Now()
	n, err := s.q.TrimAuditStreamQueue(ctx, store.TrimAuditStreamQueueParams{StreamID: r.ID, MaxRows: s.QueueCap, Now: ts(now)})
	if err != nil {
		return err
	}
	if n == 0 || r.DroppedAt.Valid && now.Sub(r.DroppedAt.Time) < dropNoticeQuiet {
		return nil
	}
	after, err := s.q.GetAuditStream(ctx, r.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	s.record(ctx, after, ActionDropped, audit.Failed, authz.Actor{}, "")
	s.tell(ctx, after, notice{kind: "auditoria-descartada", title: "Se están descartando eventos del envío de auditoría «" + after.Name + "»",
		body: fmt.Sprintf("Hay más de %d sin enviar y se descarta lo más antiguo. ", s.QueueCap) + droppedNote(after)})
	return nil
}

// droppedNote dice cuántos se descartaron, de qué fechas y cómo recuperarlos.
func droppedNote(r store.AuditStream) string {
	return fmt.Sprintf("Descartados hasta ahora: %d, entre el %s y el %s (UTC). Se recuperan con la exportación de la auditoría eligiendo esas fechas.",
		r.Dropped, r.DroppedFrom.Time.UTC().Format(time.DateOnly), r.DroppedTo.Time.UTC().Format(time.DateOnly))
}

// SendScope manda lo pendiente de los destinos de una organización (o de la instalación), el que más lleva sin intentarse
// primero. Pasado el presupuesto no empieza otro lote ni otro destino: lo que falte es del siguiente reparto. El fallo de un
// destino no corta a los demás.
func (s *Service) SendScope(ctx context.Context, org *uuid.UUID) error {
	sc := scopeOf(org)
	ctx = sc.pin(ctx)
	ids, err := s.q.DueAuditStreamsOf(ctx, store.DueAuditStreamsOfParams{OrgID: org, Now: ts(s.Now())})
	if err != nil {
		return err
	}
	// El presupuesto se mide con el reloj de verdad, no con Now.
	deadline := time.Now().Add(s.Budget)
	var errs []error
	for i, id := range ids {
		if i > 0 && (ctx.Err() != nil || !time.Now().Before(deadline)) {
			break
		}
		if err := s.drain(ctx, sc, id, deadline); err != nil {
			errs = append(errs, fmt.Errorf("destino %s: %w", id, err))
			s.postpone(ctx, id)
		}
	}
	return errors.Join(errs...)
}

// postpone trata como un fallo del destino un envío que no se pudo preparar: se ve en su página, espera antes de reintentar y
// no vuelve a ser el primero del reparto.
func (s *Service) postpone(ctx context.Context, id uuid.UUID) {
	if ctx.Err() != nil {
		return // lo cortó una parada o el plazo del trabajo, no el destino
	}
	r, err := s.q.GetAuditStream(ctx, id)
	if err == nil {
		err = s.failed(ctx, r, delivery{err: textos.ProyectoBaseAAudNoPreparado.En(idioma.ES)})
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.Warn("auditoría: no se pudo aplazar el destino", "destino", id, "error", err)
	}
}

// Send manda lo pendiente de un destino, de lote en lote. Un fallo del destino queda anotado en él (con su reintento) y no
// es un error: solo lo son los de la base.
func (s *Service) Send(ctx context.Context, id uuid.UUID, org *uuid.UUID) error {
	sc := scopeOf(org)
	return s.drain(sc.pin(ctx), sc, id, time.Now().Add(s.Budget))
}

// drain manda lotes, al menos uno, hasta vaciar la cola, fallar o pasar de deadline. ctx ya va fijado al ámbito.
func (s *Service) drain(ctx context.Context, sc Scope, id uuid.UUID, deadline time.Time) error {
	for range maxBatchesPerRun {
		more, err := s.sendBatch(ctx, sc, id)
		if err != nil || !more || !time.Now().Before(deadline) {
			return err
		}
	}
	return nil
}

// expire saca de la cola lo que el plan de la organización ya no deja consultar, y lo cuenta.
func (s *Service) expire(ctx context.Context, r store.AuditStream) (int64, time.Time, error) {
	var since time.Time
	if r.OrgID == nil || s.retention == nil {
		return 0, since, nil
	}
	now := s.Now()
	since, err := s.retention.AuditSince(ctx, *r.OrgID, now)
	if err != nil || since.IsZero() {
		return 0, since, err
	}
	n, err := s.q.DropAuditStreamRowsBefore(ctx, store.DropAuditStreamRowsBeforeParams{StreamID: r.ID, Before: ts(since)})
	if err != nil || n == 0 {
		return 0, since, err
	}
	return n, since, s.q.CountAuditStreamSkipped(ctx, store.CountAuditStreamSkippedParams{ID: r.ID, N: n, Now: ts(now), Before: ts(since)})
}

type queued struct {
	id int64
	at time.Time
}

// pendingBatch es el lote que toca: el que quedó sin confirmar, igual, o los más antiguos.
func (s *Service) pendingBatch(ctx context.Context, r store.AuditStream) ([]queued, error) {
	var out []queued
	if len(r.Inflight) > 0 {
		rows, err := s.q.AuditStreamRows(ctx, store.AuditStreamRowsParams{StreamID: r.ID, Ids: r.Inflight})
		if err != nil {
			return nil, err
		}
		for _, q := range rows {
			out = append(out, queued{q.EventID, q.EventAt.Time})
		}
	}
	if len(out) > 0 {
		return out, nil
	}
	rows, err := s.q.NextAuditStreamRows(ctx, store.NextAuditStreamRowsParams{StreamID: r.ID, MaxRows: BatchSize})
	if err != nil {
		return nil, err
	}
	for _, q := range rows {
		out = append(out, queued{q.EventID, q.EventAt.Time})
	}
	return out, nil
}

// sendBatch manda un lote. Devuelve true si conviene seguir.
func (s *Service) sendBatch(ctx context.Context, sc Scope, id uuid.UUID) (bool, error) {
	r, err := s.q.GetAuditStream(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !sc.owns(r.OrgID) {
		return false, fmt.Errorf("auditoría: el destino %s no es de la organización del trabajo", id) // idioma: no
	}
	now := s.Now()
	if !r.Active || r.PausedAt.Valid || (r.NextAttemptAt.Valid && r.NextAttemptAt.Time.After(now)) {
		return false, nil
	}
	expired, _, err := s.expire(ctx, r)
	if err != nil {
		return false, err
	}
	if expired > 0 {
		r.Inflight = nil
	}
	batch, err := s.pendingBatch(ctx, r)
	if err != nil || len(batch) == 0 {
		return false, err
	}
	events, missing, err := s.events(ctx, sc, batch)
	if err != nil {
		return false, err
	}
	if len(missing) > 0 {
		// Ya no existen (se quitó su partición): se cuentan como omitidos, a la vista.
		n, err := s.q.DropAuditStreamRows(ctx, store.DropAuditStreamRowsParams{StreamID: id, Ids: missing})
		if err != nil {
			return false, err
		}
		if err := s.q.CountAuditStreamSkipped(ctx, store.CountAuditStreamSkippedParams{ID: id, N: n, Now: ts(now)}); err != nil {
			return false, err
		}
		r.Inflight = nil
	}
	if len(events) == 0 {
		return true, nil
	}
	body, contentType, err := encode(r.Format, s.host, events)
	for err == nil && len(body) > MaxBody && len(events) > 1 {
		events = events[:len(events)/2]
		body, contentType, err = encode(r.Format, s.host, events)
	}
	if err != nil {
		return false, err
	}
	ids := make([]int64, len(events))
	for i, e := range events {
		ids[i] = e.ID
	}
	if !slices.Equal(ids, r.Inflight) {
		if err := s.q.SetAuditStreamInflight(ctx, store.SetAuditStreamInflightParams{ID: id, Inflight: ids}); err != nil {
			return false, err
		}
	}
	first, last := events[0], events[len(events)-1]
	res := s.deliver(ctx, r, outgoing{body: body, contentType: contentType, batchID: fmt.Sprintf("%d-%d-%d", first.ID, last.ID, len(events)),
		key: objectKey(r.Prefix, first, last, len(events))})
	if res.err != "" && errors.Is(ctx.Err(), context.Canceled) {
		return false, ctx.Err() // lo cortó una parada del servidor, no el destino
	}
	// Lo que pasó se anota aunque el servidor se esté parando.
	ctx = context.WithoutCancel(ctx)
	if res.status == http.StatusRequestEntityTooLarge && len(ids) > 1 {
		// El receptor no admite un cuerpo así de grande: se reserva la mitad y se prueba enseguida.
		return true, s.q.SetAuditStreamInflight(ctx, store.SetAuditStreamInflightParams{ID: id, Inflight: ids[:len(ids)/2]})
	}
	if res.err == "" {
		return true, s.q.AckAuditStream(ctx, store.AckAuditStreamParams{ID: id, Ids: ids, Now: ts(s.Now()), LastEventID: last.ID, LastEventAt: ts(last.At)})
	}
	return false, s.failed(ctx, r, res)
}

// events lee los hechos del lote, en orden. missing son los que ya no existen.
func (s *Service) events(ctx context.Context, sc Scope, batch []queued) (out []event, missing []int64, err error) {
	ids := make([]int64, len(batch))
	from, to := batch[0].at, batch[0].at
	for i, q := range batch {
		ids[i] = q.id
		if q.at.Before(from) {
			from = q.at
		}
		if q.at.After(to) {
			to = q.at
		}
	}
	rows, err := s.q.AuditStreamEvents(ctx, store.AuditStreamEventsParams{Ids: ids, FromAt: ts(from), ToAt: ts(to), OrgID: sc.org()})
	if err != nil {
		return nil, nil, err
	}
	found := make(map[int64]bool, len(rows))
	for _, a := range rows {
		// La consulta y la seguridad por filas ya acotan la organización; se comprueba también aquí.
		if sc.Org != uuid.Nil && !sc.owns(a.OrgID) {
			continue
		}
		found[a.ID] = true
		out = append(out, event{ID: a.ID, At: a.At.Time, Action: a.Action, Result: a.Result, Record: outRecord(a)})
	}
	for _, id := range ids {
		if !found[id] {
			missing = append(missing, id)
		}
	}
	return out, missing, nil
}

// outRecord es el registro que sale: el de la exportación, con las mismas censuras, más un identificador estable.
func outRecord(a store.AuditStreamEventsRow) map[string]any {
	rec := accounts.AuditLine{ID: a.ID, At: a.At.Time, Org: a.OrgSlug, Actor: a.ActorHandle, ActorKind: a.ActorKind, Action: a.Action,
		ResourceKind: a.ResourceKind, ResourceID: accounts.RedactText(a.ResourceID), Result: a.Result, IP: a.Ip, Detail: accounts.RedactDetail(a.Detail),
		OnBehalfOf: a.OnBehalfOf, TokenID: a.TokenID}.Record()
	rec["uid"] = "aud_" + strconv.FormatInt(a.ID, 10) + "_" + strconv.FormatInt(a.At.Time.UnixMicro(), 10)
	return rec
}

// failed anota el fallo y su reintento, y pausa el destino si no tiene arreglo o lleva demasiado fallando.
func (s *Service) failed(ctx context.Context, r store.AuditStream, res delivery) error {
	now := s.Now()
	if err := s.q.FailAuditStream(ctx, store.FailAuditStreamParams{ID: r.ID, Version: r.Version, Now: ts(now), LastError: res.err,
		NextAttemptAt: ts(now.Add(webhooks.Backoff(int(r.Failures) + 1)))}); err != nil {
		return err
	}
	slog.Info("auditoría: el envío no llegó", "destino", r.ID, "motivo", res.err)
	since := now
	if r.FailingSince.Valid {
		since = r.FailingSince.Time
	}
	var reason string
	switch {
	case res.fatal:
		reason = res.err
	case now.Sub(since) >= PauseAfter:
		reason = textos.ProyectoBaseAAudFallando.En(idioma.ES) + res.err
	default:
		return nil
	}
	n, err := s.q.PauseAuditStream(ctx, store.PauseAuditStreamParams{ID: r.ID, Version: r.Version, Now: ts(now), Reason: reason})
	if err != nil || n == 0 {
		return err
	}
	s.record(ctx, r, ActionPaused, audit.Failed, authz.Actor{}, "")
	s.tellPaused(ctx, r, reason)
	return nil
}

// guardado es el idioma en que se guarda el fallo de un destino.
var guardado = idioma.Con(context.Background(), string(idioma.ES))

// fallos son los fallos fijos que se guardan de un destino.
var fallos = []idioma.Texto{textos.ProyectoBaseAAudNoPreparado, textos.ProyectoBaseAAudDirNoAdmitida, textos.ProyectoBaseAAudClaveNoLeida,
	textos.ProyectoBaseAAudCuboNoValido, textos.ProyectoBaseAAudDirNoValida, textos.ProyectoBaseAAudTokenNoLeido, textos.ProyectoBaseAAudYaNoExiste}

// ParaLeer es un fallo guardado de un destino (LastError, PausedReason) en el idioma de ctx. Se guarda en español; lo que no
// se reconozca sale como está.
func ParaLeer(ctx context.Context, fallo string) string {
	if idioma.Actual(ctx) == idioma.ES {
		return fallo
	}
	if resto, ok := strings.CutPrefix(fallo, textos.ProyectoBaseAAudFallando.En(idioma.ES)); ok {
		return textos.ProyectoBaseAAudFallando.T(ctx) + ParaLeer(ctx, resto)
	}
	for _, t := range fallos {
		if fallo == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	resto, ok := strings.CutPrefix(fallo, textos.ProyectoBaseAAudRespondio.T(guardado, ""))
	if !ok {
		return fallo
	}
	estado, cola := resto, ""
	if i := strings.IndexByte(resto, ' '); i >= 0 {
		estado, cola = resto[:i], resto[i:]
	}
	out := textos.ProyectoBaseAAudRespondio.T(ctx, estado)
	if cola == textos.ProyectoBaseAAudSinRedirigir.En(idioma.ES) {
		return out + textos.ProyectoBaseAAudSinRedirigir.T(ctx)
	}
	for _, pista := range s3Hints {
		if codigo, ok := strings.CutSuffix(cola, pista.En(idioma.ES)); ok {
			return out + codigo + pista.T(ctx)
		}
	}
	return out + cola
}

// Path es la página de los destinos de un ámbito.
func Path(orgSlug string) string {
	if orgSlug == "" {
		return "/admin/auditoria/envio"
	}
	return "/orgs/" + url.PathEscape(orgSlug) + "/auditoria/envio"
}

// tellPaused avisa de una pausa, diciendo cuánto se guarda y lo que ya se haya descartado.
func (s *Service) tellPaused(ctx context.Context, r store.AuditStream, reason string) {
	body := reason + fmt.Sprintf(" Se guardan hasta %d eventos pendientes, y por encima se descarta lo más antiguo. Al reanudar, el envío sigue desde donde quedó.", s.QueueCap)
	if r.Dropped > 0 {
		body += " " + droppedNote(r)
	}
	s.tell(ctx, r, notice{kind: "auditoria-pausada", title: "Se pausó el envío de auditoría «" + r.Name + "»", body: body})
}

// tellChanged avisa a los demás que administran de que alguien creó, cambió o quitó un destino de la auditoría.
func (s *Service) tellChanged(ctx context.Context, r store.AuditStream, actor authz.Actor, did, detail string) {
	s.tell(ctx, r, notice{kind: "auditoria-cambiada", except: actor.ID,
		title: "@" + actor.Handle + " " + did + " el envío de auditoría «" + r.Name + "»",
		body:  detail + " Si no lo esperabas, revisa los destinos y la auditoría."})
}

// target es a dónde apunta un destino, sin la ruta ni nada de sus claves.
func target(r store.AuditStream) string {
	host := r.Url
	if u, err := url.Parse(r.Url); err == nil {
		host = u.Host
	}
	if r.Kind == KindS3 {
		return "el cubo " + r.Bucket + " de " + host
	}
	return host
}

type notice struct {
	kind, title, body string
	except            uuid.UUID // quien lo hizo no necesita que se lo cuenten
}

// tell deja un aviso en la bandeja de quien administra: los dueños de la organización, o la administración.
func (s *Service) tell(ctx context.Context, r store.AuditStream, n notice) {
	var to []uuid.UUID
	slug := ""
	if r.OrgID == nil {
		ids, err := s.q.ListActiveInstanceAdmins(ctx)
		if err != nil {
			slog.Warn("auditoría: no se pudo avisar", "destino", r.ID, "error", err)
			return
		}
		to = ids
	} else {
		org, err := s.q.GetOrg(ctx, *r.OrgID)
		if err != nil {
			slog.Warn("auditoría: no se pudo avisar", "destino", r.ID, "error", err)
			return
		}
		slug = org.Slug
		members, err := s.q.ListOrgMembers(ctx, *r.OrgID)
		if err != nil {
			slog.Warn("auditoría: no se pudo avisar", "destino", r.ID, "error", err)
			return
		}
		for _, m := range members {
			if m.Role == string(authz.RoleOwner) && m.Kind == "person" && !m.DisabledAt.Valid && !m.OwnerPending {
				to = append(to, m.UserID)
			}
		}
	}
	// Un destino recién quitado ya no tiene página: su aviso lleva a la lista.
	href := Path(slug) + "/" + r.ID.String()
	if _, err := s.q.GetAuditStream(ctx, r.ID); errors.Is(err, pgx.ErrNoRows) {
		href = Path(slug)
	}
	for _, user := range to {
		if user == n.except {
			continue
		}
		if _, err := s.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: user, Kind: n.kind, Urgency: "inmediata",
			Subject: "auditoria-envio:" + r.ID.String(), Title: n.title, Body: n.body, Href: href, Detail: []byte("{}")}); err != nil {
			slog.Warn("auditoría: no se pudo avisar", "destino", r.ID, "error", err)
		}
	}
}

type outgoing struct {
	body                      []byte
	contentType, batchID, key string
}

type delivery struct {
	status int
	err    string // vacío: el destino confirmó
	fatal  bool   // reintentar no lo arregla
}

// deliver hace una petición al destino. Ni la dirección ni la respuesta se guardan o se registran.
func (s *Service) deliver(ctx context.Context, r store.AuditStream, out outgoing) delivery {
	if err := webhooks.CheckURL(r.Url, s.allowPrivate); err != nil {
		return delivery{err: textos.ProyectoBaseAAudDirNoAdmitida.En(idioma.ES), fatal: true}
	}
	key, err := s.open(r.ID, "secret", r.SecretSealed)
	if err != nil {
		return delivery{err: textos.ProyectoBaseAAudClaveNoLeida.En(idioma.ES), fatal: true}
	}
	// El detalle lleva nombres y títulos que escribió la gente. Antes de firmar.
	out.body = []byte(secretos.TaparPropios(string(out.body)))
	var req *http.Request
	if r.Kind == KindS3 {
		req, err = s3Request(ctx, s3Target{endpoint: r.Url, region: r.Region, bucket: r.Bucket, accessKey: r.AccessKeyID, secretKey: key}, out.key, out.body, out.contentType, s.Now())
		if err != nil {
			return delivery{err: textos.ProyectoBaseAAudCuboNoValido.En(idioma.ES), fatal: true}
		}
	} else {
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, r.Url, bytes.NewReader(out.body))
		if err != nil {
			return delivery{err: textos.ProyectoBaseAAudDirNoValida.En(idioma.ES), fatal: true}
		}
		req.Header.Set("Content-Type", out.contentType)
		req.Header.Set("Jighub-Batch-Id", out.batchID)
		req.Header.Set(webhooks.HeaderSignature, s.signature(r, key, out.body))
		if len(r.TokenSealed) > 0 {
			token, err := s.open(r.ID, "token", r.TokenSealed)
			if err != nil {
				return delivery{err: textos.ProyectoBaseAAudTokenNoLeido.En(idioma.ES), fatal: true}
			}
			switch r.Format {
			case FormatSplunk:
				req.Header.Set("Authorization", "Splunk "+token)
			case FormatDatadog:
				req.Header.Set("DD-API-KEY", token)
			default:
				req.Header.Set("Authorization", "Bearer "+token)
			}
		}
	}
	req.Header.Set("User-Agent", "jighub-auditoria")
	resp, err := s.client.Do(req)
	if err != nil {
		return delivery{err: webhooks.PublicError(err)}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	d := delivery{status: resp.StatusCode}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
	case resp.StatusCode == http.StatusGone:
		d.err, d.fatal = textos.ProyectoBaseAAudYaNoExiste.En(idioma.ES), true
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		d.err = textos.ProyectoBaseAAudRespondio.T(guardado, strconv.Itoa(resp.StatusCode)) + textos.ProyectoBaseAAudSinRedirigir.En(idioma.ES)
	default:
		d.err = textos.ProyectoBaseAAudRespondio.T(guardado, strconv.Itoa(resp.StatusCode))
		if r.Kind == KindS3 {
			if code := s3ErrorCode(body); code != "" {
				d.err += " (" + code + ")" + s3Hints[code].En(idioma.ES)
			}
		}
	}
	return d
}

// Test manda un evento de prueba, sin tocar la cola. Devuelve lo que respondió el destino.
func (s *Service) Test(ctx context.Context, sc Scope, id uuid.UUID, actor authz.Actor, orgSlug, ip string) (int, error) {
	ctx = sc.pin(ctx)
	r, err := s.row(ctx, sc, id)
	if err != nil {
		return 0, err
	}
	hit, err := s.q.HitThrottle(ctx, store.HitThrottleParams{Key: "audit-test:" + id.String(), WindowSeconds: time.Minute.Seconds()})
	if err != nil {
		return 0, err
	}
	if hit.Hits > TestsPerMinute {
		wait := max(hit.WindowStart.Time.Add(time.Minute).Sub(s.Now()), time.Second)
		return 0, textos.ProyectoBaseAConTexto(&accounts.Error{Kind: accounts.KindRate, Msg: errDemasiadasPruebas.En(idioma.ES), Retry: wait}, errDemasiadasPruebas)
	}
	now := s.Now()
	trial := uuid.New()
	rec := accounts.AuditLine{At: now, Org: orgSlug, Actor: actor.Handle, ActorKind: "person", Action: ActionTested, ResourceKind: resourceKind,
		ResourceID: id.String(), Result: audit.OK, IP: ip, Detail: []byte(`{"prueba":true}`)}.Record()
	rec["uid"] = "prueba_" + trial.String()
	body, contentType, err := encode(r.Format, s.host, []event{{At: now, Action: ActionTested, Result: audit.OK, Record: rec}})
	if err != nil {
		return 0, err
	}
	res := s.deliver(ctx, r, outgoing{body: body, contentType: contentType, batchID: "prueba-" + trial.String(), key: r.Prefix + "jighub-prueba/" + trial.String() + ".jsonl"})
	if res.err != "" {
		s.record(ctx, r, ActionTested, audit.Failed, actor, ip)
		return res.status, &accounts.Error{Kind: accounts.KindConflict, Msg: textos.ProyectoBaseAAudPrueba.T(ctx) + ParaLeer(ctx, res.err)}
	}
	if err := s.q.RetryAuditStreamNow(ctx, id); err != nil {
		return res.status, err
	}
	s.record(ctx, r, ActionTested, audit.OK, actor, ip)
	return res.status, nil
}

// signature es la cabecera de un envío. Recién cambiada la clave lleva dos firmas v1, la de la nueva y la de la anterior.
func (s *Service) signature(r store.AuditStream, key string, body []byte) string {
	at := s.Now()
	header := webhooks.Sign(key, at, body)
	if len(r.PreviousSecretSealed) == 0 || !r.PreviousSecretUntil.Valid || !at.Before(r.PreviousSecretUntil.Time) {
		return header
	}
	previous, err := s.open(r.ID, "secret", r.PreviousSecretSealed)
	if err != nil {
		return header
	}
	_, v1, _ := strings.Cut(webhooks.Sign(previous, at, body), ",")
	return header + "," + v1
}
