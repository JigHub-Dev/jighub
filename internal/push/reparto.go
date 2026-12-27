package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // las horas de silencio van en la zona de cada dispositivo, también en una imagen sin zonas

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/avisoref"
	"jighub/internal/callado"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

const (
	margin      = 10 * time.Second // lo más reciente se deja: puede haber filas anteriores aún sin confirmar
	between     = time.Minute      // un envío por dispositivo y minuto
	perHour     = 8                // envíos por dispositivo y hora; pasados, solo sale enseguida lo roto
	maxFailures = 10
	maxWait     = time.Hour
	perPass     = 200 // dispositivos por pasada
	perDevice   = 100 // avisos de jighub, y otros tantos de la conversación, que se juntan de una vez: solo de las clases que quiere
	maxRounds   = 10  // tandas de perDevice que se leen para juntarlos, si algunos no son para esa persona
	inbox       = "/avisos"
)

// Las clases que se pueden elegir, cada una con su interruptor, salvo lo de algo que se sigue (classFollow), que va con el de
// revisión y solo cambia lo que dice. Pasado el tope por hora solo sale enseguida classBroken.
const (
	classBroken = iota
	classReview
	classMention
	classFollow
	classQuestion
	classStuck
	classStall
	classLimit
	classIdle
	classDrained
)

var classTitle = [...]idioma.Texto{
	textos.EnjambrePartePushClaseRoto,
	textos.EnjambrePartePushClaseRevision,
	textos.EnjambrePartePushClaseMencion,
	textos.EnjambrePartePushClaseSeguido,
	textos.EnjambrePartePushClasePregunta,
	textos.EnjambrePartePushClaseAtascado,
	textos.EnjambrePartePushClaseEnjambre,
	textos.EnjambrePartePushClaseTope,
	textos.EnjambrePartePushClaseParado,
	textos.EnjambrePartePushClaseCola,
}

// noticeClass y convClass son los tipos de aviso que van al teléfono, de jighub y de la conversación, con su clase. De
// analisis-grave y de cola-agentes la consulta solo trae el inmediato y el de «quedó sin tareas».
var (
	noticeClass = map[string]int{
		"incidente": classBroken, "reversion": classBroken, "reparacion": classBroken, "atascado": classBroken, "analisis-grave": classBroken,
		"aprobacion": classReview, "propuesta": classReview,
		"mencion":           classMention,
		"pregunta":          classQuestion,
		"agente-atascado":   classStuck,
		"enjambre-atascado": classStall,
		"tope-agente":       classLimit, "presupuesto": classLimit,
		"parado":       classIdle,
		"cola-agentes": classDrained,
	}
	convClass = map[string]int{
		"mention": classMention, "review_request": classReview,
		"follow_comment": classFollow, "follow_version": classFollow, "follow_merged": classFollow, "follow_closed": classFollow,
		"follow_approved": classFollow, "follow_changes": classFollow,
	}
)

func wants(d store.PushDevice, class int) bool {
	return [...]bool{d.Broken, d.Review, d.Mentions, d.Review, d.Questions, d.AgentStuck, d.SwarmStall, d.Limits, d.AgentIdle, d.QueueDrained}[class]
}

// wanted son los tipos de aviso de classes que el dispositivo quiere.
func wanted(d store.PushDevice, classes map[string]int) []string {
	kinds := []string{}
	for kind, class := range classes {
		if wants(d, class) {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

type item struct {
	class                  int
	title, body, path, tag string
}

// message es la carga que recibe sw.js.
type message struct {
	T   string `json:"t"`
	B   string `json:"b"`
	U   string `json:"u"`
	Tag string `json:"tag"`
}

// Flush manda a cada dispositivo al que le toca lo que tiene sin avisar, junto en un solo envío. Devuelve cuántos salieron. Un
// envío que falla queda anotado en su dispositivo; solo los fallos de la base se devuelven.
func (s *Service) Flush(ctx context.Context) (int, error) {
	due, err := s.q.ListDuePushDevices(ctx, store.ListDuePushDevicesParams{MarginSeconds: int32(s.Margin / time.Second), MaxRows: perPass})
	if err != nil {
		return 0, err
	}
	sent, errs := 0, []error(nil)
	for _, row := range due {
		if ctx.Err() != nil {
			break
		}
		ok, err := s.deliver(ctx, row.PushDevice, row.Cutoff)
		if err != nil {
			errs = append(errs, err)
		}
		if ok {
			sent++
		}
	}
	return sent, errors.Join(errs...)
}

// current relee un dispositivo: la lista se leyó al empezar la tanda y desde entonces pudo cerrarse la sesión, quitarse o cambiar
// lo que quiere. ok es falso si ya no hay que enviarle.
func (s *Service) current(ctx context.Context, d store.PushDevice) (now store.PushDevice, ok bool, err error) {
	now, err = s.q.GetPushDevice(ctx, store.GetPushDeviceParams{ID: d.ID, UserID: d.UserID})
	if errors.Is(err, pgx.ErrNoRows) {
		return now, false, nil
	}
	return now, err == nil, err
}

// unchanged dice si lo armado para a sigue valiendo para b: misma sesión (con ella se miraron los permisos), misma dirección y
// mismas preferencias.
func unchanged(a, b store.PushDevice) bool {
	sameMinute := func(x, y *int16) bool { return x == nil && y == nil || x != nil && y != nil && *x == *y }
	return bytes.Equal(a.SessionTokenHash, b.SessionTokenHash) && a.Endpoint == b.Endpoint && a.ShowText == b.ShowText &&
		a.Broken == b.Broken && a.Review == b.Review && a.Mentions == b.Mentions &&
		a.Questions == b.Questions && a.AgentStuck == b.AgentStuck && a.SwarmStall == b.SwarmStall && a.Limits == b.Limits &&
		a.AgentIdle == b.AgentIdle && a.QueueDrained == b.QueueDrained &&
		sameMinute(a.QuietFrom, b.QuietFrom) && sameMinute(a.QuietTo, b.QuietTo)
}

func (s *Service) deliver(ctx context.Context, listed store.PushDevice, cutoff pgtype.Timestamptz) (bool, error) {
	d, ok, err := s.current(ctx, listed)
	if !ok {
		return false, err
	}
	// En silencio no se mira nada ni se avanza: al terminar sale todo junto.
	if until, quiet := QuietUntil(s.Now(), d); quiet {
		return false, s.q.PushPostpone(ctx, store.PushPostponeParams{ID: d.ID, NextAt: pgtype.Timestamptz{Time: until, Valid: true}})
	}
	lang := ctx // el envío va en el idioma de la cuenta del dispositivo
	if u, err := s.q.GetUser(ctx, d.UserID); err == nil {
		lang = idioma.Con(ctx, u.Language)
	}
	items, full, err := s.pending(lang, d, cutoff)
	if err != nil {
		return false, err
	}
	if len(items) == 0 {
		return false, s.q.PushNothing(ctx, store.PushNothingParams{ID: d.ID, SeenUntil: cutoff})
	}
	if ok, err := s.hourSlot(ctx, d, items); !ok {
		return false, err
	}
	m := compose(lang, items, d.ShowText, full)
	m.U = avisoref.Marked(m.U) // sin sesión, al tocarlo se va a entrar y de vuelta (internal/web/aviso_sin_sesion.go)
	payload, err := encode(m)
	if err != nil {
		s.returnSlot(ctx, d)
		return false, err
	}
	// Otra vez justo antes de enviar. Si algo cambió, se arma de nuevo en la pasada siguiente.
	if latest, ok, err := s.current(ctx, d); !ok || !unchanged(d, latest) {
		s.returnSlot(ctx, d)
		return false, err
	}
	sendErr := s.Sender.Send(ctx, Subscription{Endpoint: d.Endpoint, P256dh: d.P256dh, Auth: d.Auth}, payload)
	if sendErr != nil && ctx.Err() != nil {
		s.returnSlot(ctx, d)
		return false, nil // se acabó la tanda: no es un fallo del dispositivo
	}
	return sendErr == nil, s.record(context.WithoutCancel(ctx), d, cutoff, sendErr)
}

// hourSlot dice si a este dispositivo aún le cabe un envío en la hora, para que muchos agentes no lo hagan sonar sin parar. Lo
// que no cabe no se da por avisado: se junta y sale cuando pase la hora, o antes si algo se rompe.
func (s *Service) hourSlot(ctx context.Context, d store.PushDevice, items []item) (bool, error) {
	row, err := s.q.HitThrottle(ctx, store.HitThrottleParams{Key: slotKey(d), WindowSeconds: time.Hour.Seconds()})
	if err != nil {
		return false, err
	}
	if int(row.Hits) <= perHour || slices.ContainsFunc(items, func(it item) bool { return it.class == classBroken }) {
		return true, nil
	}
	return false, s.q.PushPostpone(ctx, store.PushPostponeParams{ID: d.ID, NextAt: pgtype.Timestamptz{Time: s.Now().Add(between), Valid: true}})
}

func slotKey(d store.PushDevice) string { return "push:hora:" + d.ID.String() }

// returnSlot devuelve el envío que apartó hourSlot: al final no salió. Si no se puede, esa hora le cabe uno menos.
func (s *Service) returnSlot(ctx context.Context, d store.PushDevice) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.q.ReturnThrottle(ctx, slotKey(d)); err != nil {
		slog.Warn("push: no se pudo devolver un envío que no salió", "dispositivo", d.ID, "error", err)
	}
}

func (s *Service) record(ctx context.Context, d store.PushDevice, cutoff pgtype.Timestamptz, sendErr error) error {
	var busy *BusyError
	switch {
	case sendErr == nil:
		return s.q.PushDelivered(ctx, store.PushDeliveredParams{ID: d.ID, SeenUntil: cutoff, WaitSeconds: int32(between / time.Second)})
	case errors.Is(sendErr, ErrGone):
		return s.q.DropPushDevice(ctx, store.DropPushDeviceParams{ID: d.ID, Endpoint: d.Endpoint})
	case errors.As(sendErr, &busy):
		at := s.Now().Add(min(max(busy.After, between), maxWait))
		return s.q.PushPostpone(ctx, store.PushPostponeParams{ID: d.ID, NextAt: pgtype.Timestamptz{Time: at, Valid: true}})
	}
	slog.Warn("push: no salió un aviso", "dispositivo", d.ID, "fallos", d.Failures+1, "error", sendErr)
	if d.Failures+1 >= maxFailures {
		return s.q.DropPushDevice(ctx, store.DropPushDeviceParams{ID: d.ID, Endpoint: d.Endpoint})
	}
	wait := min(between<<min(d.Failures, 6), maxWait)
	return s.q.PushFailed(ctx, store.PushFailedParams{ID: d.ID, WaitSeconds: int32(wait / time.Second)})
}

// as es el contexto con el que se pregunta por los permisos: la sesión de la que cuelga el dispositivo, con lo que exija («solo
// con SSO») o recorte (sesión nacida del SSO de una organización). El uuid es esa organización, o Nil si no está recortada.
func (s *Service) as(ctx context.Context, session []byte) (context.Context, uuid.UUID, error) {
	ctx = authz.WithSession(ctx, session)
	if s.Cloud {
		ctx = authz.OnlyAdminEnterprise(ctx)
	}
	row, err := s.q.GetSessionSSOScope(ctx, session)
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, uuid.Nil, nil
	} else if err != nil {
		return ctx, uuid.Nil, err
	}
	if row.WholeAccount && !s.Cloud {
		return ctx, uuid.Nil, nil
	}
	return authz.WithSSOSession(ctx, authz.SSOSession{UserID: row.UserID, OrgID: row.OrgID, Open: true, Narrow: true}), row.OrgID, nil
}

// pending es lo que hay que contarle a un dispositivo hasta el corte: de sus clases y de proyectos que esa persona puede leer
// ahora. full dice que había más de lo que se miró.
func (s *Service) pending(ctx context.Context, d store.PushDevice, cutoff pgtype.Timestamptz) (items []item, full bool, err error) {
	u, err := s.q.GetUser(ctx, d.UserID)
	if err != nil {
		return nil, false, err
	}
	if u.DisabledAt.Valid {
		return nil, false, nil
	}
	as, onlyOrg, err := s.as(ctx, d.SessionTokenHash)
	if err != nil {
		return nil, false, err
	}
	actor, reader := authz.ActorOf(u), notify.NewReader(s.q)
	muted, err := callado.Projects(ctx, s.q, d.UserID)
	if err != nil {
		return nil, false, err
	}
	hidden := []uuid.UUID{} // los que no lee: la tanda siguiente ya no los trae
	reads := func(project, org uuid.UUID) (bool, error) {
		if onlyOrg != uuid.Nil && org != onlyOrg {
			return false, nil
		}
		ok, err := reader.Reads(as, actor, project)
		if err == nil && !ok && !slices.Contains(hidden, project) {
			hidden = append(hidden, project)
		}
		return ok, err
	}
	seen := map[string]bool{} // una mención puede estar como aviso y en la conversación
	add := func(it item) {
		if it.path != inbox && seen[it.path] {
			return
		}
		seen[it.path] = true
		it.title, it.body = tapado.Texto(it.title), tapado.Texto(it.body) // antes de recortar (compose)
		items = append(items, it)
	}
	var org *uuid.UUID // las listas se cortan a perDevice, así que lo que no es suyo se descarta ya en la consulta
	if onlyOrg != uuid.Nil {
		org = &onlyOrg
	}
	for round, kept, upto, before := 1, 0, cutoff, int64(math.MaxInt64); ; round++ {
		notices, err := s.q.ListPushNotices(ctx, store.ListPushNoticesParams{UserID: d.UserID, Since: d.SeenUntil, Upto: upto, BeforeID: before,
			Hidden: hidden, Kinds: wanted(d, noticeClass), OnlyOrg: org, MaxRows: perDevice})
		if err != nil {
			return nil, false, err
		}
		for _, n := range notices {
			if kept == perDevice {
				break
			}
			class, ok := noticeClass[n.Kind]
			if !ok || !wants(d, class) || muted.Mutes(&n.ProjectID, n.Kind) {
				continue
			}
			title, body := textos.AvisoGuardado(ctx, n.Kind, n.Title), textos.AvisoGuardado(ctx, n.Kind, n.Body)
			switch n.Kind {
			case "pregunta": // su título y su cuerpo llevan lo que escribió el agente: no salen
				title, body = textos.EnjambrePartePushPregunta.T(ctx, n.ByAgent), questionBody(ctx, d.Tz, n.HasFallback, n.ExpiresAt.Time)
				if n.Blocked {
					title += " " + textos.EnjambrePartePushEstaParado.T(ctx)
				}
			case "tope-agente", "parado": // el cuerpo puede llevar el motivo que escribió quien lo paró, o la tarea que escribió el agente
				body = ""
			}
			if n.ProjectID == uuid.Nil { // un tope o un presupuesto sin proyecto: es de la cuenta; recortada a una organización, no
				if onlyOrg != uuid.Nil {
					continue
				}
			} else {
				if ok, err := reads(n.ProjectID, n.OrgID); err != nil {
					return nil, false, err
				} else if !ok {
					continue
				}
				// Algunos avisos piden más que leer el proyecto (el de análisis, poder entrar cambios).
				if ok, err := reader.Sees(as, actor, n.Kind, n.ProjectID); err != nil {
					return nil, false, err
				} else if !ok {
					continue
				}
				title = notify.WithProject(n.OrgSlug+"/"+n.ProjectSlug, title)
			}
			kept++
			add(item{class: class, title: title, body: body, path: safePath(n.Href), tag: fmt.Sprintf("n%d", n.ID)})
		}
		if len(notices) < perDevice && kept < perDevice {
			break
		}
		if kept == perDevice || round == maxRounds {
			full = true
			break
		}
		last := notices[len(notices)-1]
		upto, before = last.UpdatedAt, last.ID
	}
	for round, kept, upto, beforeConv := 1, 0, cutoff, uuid.Max; ; round++ {
		conv, err := s.q.ListPushConvNotices(ctx, store.ListPushConvNoticesParams{UserID: d.UserID, Since: d.SeenUntil, Upto: upto, BeforeID: beforeConv,
			Hidden: hidden, Kinds: wanted(d, convClass), OnlyOrg: org, MaxRows: perDevice})
		if err != nil {
			return nil, false, err
		}
		for _, n := range conv {
			if kept == perDevice {
				break
			}
			class, ok := convClass[n.Kind]
			if !ok || !wants(d, class) || muted.Mutes(&n.ProjectID, n.Kind) {
				continue
			}
			if ok, err := reads(n.ProjectID, n.OrgID); err != nil {
				return nil, false, err
			} else if !ok {
				continue
			}
			ref, path := n.SubjectKind+" "+n.SubjectKey, inbox
			if s.Subject != nil {
				if r, p := s.Subject(ctx, n.SubjectKind, n.SubjectKey); r != "" {
					ref, path = r, "/"+url.PathEscape(n.OrgSlug)+"/"+url.PathEscape(n.ProjectSlug)+p
					if n.CommentID != nil {
						path += "#c-" + n.CommentID.String()
					}
				}
			}
			ref = notify.SubjectName(ctx, n.SubjectKind, n.SubjectKey, ref)
			verb := textos.EnjambrePartePushPidioRevisar.T(ctx)
			if n.Kind == "mention" {
				verb = textos.EnjambrePartePushTeMenciono.T(ctx)
			}
			if v, ok := notify.FollowVerb(n.Kind); ok {
				verb = v.T(ctx)
			}
			title := notify.WithProject(n.OrgSlug+"/"+n.ProjectSlug, n.FromName+" "+verb+" "+ref)
			kept++
			add(item{class: class, title: title, body: n.Excerpt, path: safePath(path), tag: "c" + n.ID.String()})
		}
		if len(conv) < perDevice && kept < perDevice {
			break
		}
		if kept == perDevice || round == maxRounds {
			full = true
			break
		}
		last := conv[len(conv)-1]
		upto, beforeConv = last.CreatedAt, last.ID
	}
	return items, full, nil
}

// questionBody es lo que se dice de una pregunta: si tiene respuesta por defecto y cuándo vence, en la zona del dispositivo.
// La respuesta en sí la escribió el agente y se lee en la página.
func questionBody(ctx context.Context, tz string, fallback bool, expires time.Time) string {
	due := textos.EnjambrePartePushVence.T(ctx, idioma.DiaHora(ctx, expires.In(zone(tz))))
	if fallback {
		return due + " " + textos.EnjambrePartePushSigueSola.T(ctx)
	}
	return due + " " + textos.EnjambrePartePushSinRespuesta.T(ctx)
}

// zone es la zona horaria del dispositivo; si no se conoce, UTC.
func zone(tz string) *time.Location {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

// encode pasa el aviso a JSON; si no cabe, va sin texto y lleva a los avisos.
func encode(m message) ([]byte, error) {
	b, err := json.Marshal(m)
	if err == nil && len(b) > maxPayload {
		m.B, m.U = "", inbox
		b, err = json.Marshal(m)
	}
	return b, err
}

// safePath deja solo una ruta de jighub; sw.js, además, no abre nada de otro origen.
func safePath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.Contains(p, "\\") || len(p) > 512 {
		return inbox
	}
	return p
}

// compose arma el aviso. Sin showText no lleva nada de lo avisado: solo la clase y cuántos.
func compose(ctx context.Context, items []item, showText, full bool) message {
	if len(items) == 1 {
		it := items[0]
		m := message{T: classTitle[it.class].T(ctx), B: textos.EnjambrePartePushTocaParaVer.T(ctx), U: it.path, Tag: it.tag}
		if showText {
			m.T, m.B = clip(it.title, 120), clip(it.body, 300)
			if m.B == "" {
				m.B = classTitle[it.class].T(ctx)
			}
		}
		return m
	}
	m := message{T: textos.EnjambrePartePushNuevos.T(ctx, len(items)), U: inbox, Tag: "resumen"}
	if !slices.ContainsFunc(items, func(it item) bool { return it.class != classQuestion }) {
		m.U = "/" // todas se contestan en Inicio
	}
	if full {
		m.T = textos.EnjambrePartePushMuchos.T(ctx)
	}
	var lines []string
	if showText {
		for _, it := range items[:min(len(items), 3)] {
			lines = append(lines, clip(it.title, 90))
		}
		if rest := len(items) - len(lines); rest > 0 {
			lines = append(lines, textos.EnjambrePartePushYMas.T(ctx, rest))
		}
	} else {
		var count [len(classTitle)]int
		for _, it := range items {
			count[it.class]++
		}
		for class, n := range count {
			if n > 0 {
				lines = append(lines, fmt.Sprintf("%s: %d", classTitle[class].T(ctx), n))
			}
		}
	}
	m.B = strings.Join(lines, "\n")
	return m
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// QuietUntil dice si en now son horas de silencio del dispositivo y cuándo terminan.
func QuietUntil(now time.Time, d store.PushDevice) (time.Time, bool) {
	if d.QuietFrom == nil || d.QuietTo == nil || *d.QuietFrom == *d.QuietTo {
		return time.Time{}, false
	}
	loc := zone(d.Tz)
	t := now.In(loc)
	m, from, to := t.Hour()*60+t.Minute(), int(*d.QuietFrom), int(*d.QuietTo)
	if from < to && (m < from || m >= to) || from > to && m < from && m >= to {
		return time.Time{}, false
	}
	end := time.Date(t.Year(), t.Month(), t.Day(), to/60, to%60, 0, 0, loc)
	if !end.After(t) {
		end = time.Date(t.Year(), t.Month(), t.Day()+1, to/60, to%60, 0, 0, loc)
	}
	return end, true
}

// Test manda el aviso de prueba a un dispositivo de la cuenta, sin mirar el silencio: se pide a propósito.
func (s *Service) Test(ctx context.Context, user, device uuid.UUID) error {
	d, err := s.q.GetPushDevice(ctx, store.GetPushDeviceParams{ID: device, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	payload, err := json.Marshal(message{T: textos.EnjambrePartePushPrueba.T(ctx), B: textos.EnjambrePartePushPruebaCuerpo.T(ctx), U: "/ajustes/telefono", Tag: "prueba"})
	if err != nil {
		return err
	}
	err = s.Sender.Send(ctx, Subscription{Endpoint: d.Endpoint, P256dh: d.P256dh, Auth: d.Auth}, payload)
	if errors.Is(err, ErrGone) {
		if derr := s.q.DropPushDevice(context.WithoutCancel(ctx), store.DropPushDeviceParams{ID: d.ID, Endpoint: d.Endpoint}); derr != nil {
			return derr
		}
	}
	return err
}
