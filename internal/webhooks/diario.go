package webhooks

// El parte diario del enjambre en el chat (docs/WEBHOOKS.md): apagado por omisión, lo enciende en un webhook de proyecto una
// persona que puede crearlo, nunca un agente, a una hora y en una zona. Lleva cifras y enlaces, nunca títulos, motivos, gasto ni
// texto escrito por nadie. Sale como una entrega más (mismos topes, reintentos, historial y pausa), una vez al día y solo si
// pasó algo. Se arma con los permisos de quien lo encendió y se apaga cuando deja de poder.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// DailyReport es el tipo de la entrega del parte diario. No está en Types: no se pide como evento, se enciende con su hora.
const DailyReport = "report.daily"

const (
	dailyBatch = 200
	// dailyMaxWindow es lo más atrás que cuenta un parte, si llevaba tiempo sin salir.
	dailyMaxWindow = 7 * 24 * time.Hour
)

// Daily es cuándo sale el parte diario de un webhook.
type Daily struct {
	Hour int
	Zone string // vacía: UTC
}

// Lo que se dice al no poder encenderlo.
var (
	ErrDailyScope  = errors.New("el parte diario es de los webhooks de un proyecto en formato de chat (slack, discord, teams o telegram)")
	ErrDailyHour   = errors.New("la hora del parte diario va de 0 a 23")
	ErrDailyZone   = errors.New("la zona horaria va como «America/Bogota», «Europe/Madrid» o «UTC»")
	ErrDailyDenied = errors.New("el parte diario lo enciende una persona que puede cambiar este webhook y es miembro del proyecto; un agente, no")
)

// DailyFigures son las cifras de un parte: solo números.
type DailyFigures struct {
	Landed, Reverted, Red, Stuck, Waiting int
	RedOpen                               bool
	// Happened dice si pasó algo nuevo en el tramo; lo que ya esperaba o estaba atascado se cuenta, pero no hace salir un parte.
	Happened bool
	// Partial: alguna fuente no se pudo leer.
	Partial bool
}

// DailyCounter cuenta lo de p entre since y until con lo que actor puede ver. Lo pone la capa web.
type DailyCounter func(ctx context.Context, actor authz.Actor, p store.Project, since, until time.Time) (DailyFigures, error)

// CheckDaily valida que un webhook con ese alcance y formato admita el parte a esa hora, y devuelve cómo queda guardado.
func CheckDaily(ofProject bool, format string, d Daily) (Daily, *time.Location, error) {
	d.Zone = cmp.Or(strings.TrimSpace(d.Zone), "UTC")
	if !ofProject || !IsChat(format) {
		return d, nil, ErrDailyScope
	}
	if d.Hour < 0 || d.Hour > 23 {
		return d, nil, ErrDailyHour
	}
	// «Local» sería la zona del servidor, que quien lo escribe no conoce.
	if d.Zone == "Local" || len(d.Zone) > 64 {
		return d, nil, ErrDailyZone
	}
	loc, err := time.LoadLocation(d.Zone)
	if err != nil {
		return d, nil, ErrDailyZone
	}
	return d, loc, nil
}

// SetDaily enciende (d) o apaga (nil) el parte diario de un webhook. by responde de él: con sus permisos se arma cada día.
// Encendido después de la hora pedida, el primero sale mañana.
func (s *Service) SetDaily(ctx context.Context, id, by uuid.UUID, d *Daily) (Hook, error) {
	w, err := s.q.GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Hook{}, ErrNotFound
	} else if err != nil {
		return Hook{}, err
	}
	p := store.SetWebhookDailyParams{ID: id}
	if d != nil {
		next, loc, err := CheckDaily(w.ProjectID != nil, w.Format, *d)
		if err != nil {
			return Hook{}, err
		}
		_, _, may, err := s.mayReport(ctx, by, *w.ProjectID)
		if err != nil {
			return Hook{}, err
		}
		if !may {
			return Hook{}, ErrDailyDenied
		}
		// Guardar lo mismo no toca nada: el de hoy, si aún no salió, sigue pendiente.
		if w.DailyHour != nil && int(*w.DailyHour) == next.Hour && w.DailyZone == next.Zone && w.DailyBy != nil && *w.DailyBy == by {
			return hookOf(s.opened(w)), nil
		}
		hour := int16(next.Hour)
		p.Hour, p.Zone, p.SetBy = &hour, next.Zone, &by
		if local := s.now().In(loc); local.Hour() >= next.Hour {
			p.Passed = local.Format("2006-01-02")
		}
	}
	w, err = s.q.SetWebhookDaily(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		return Hook{}, ErrNotFound
	} else if err != nil {
		return Hook{}, err
	}
	return hookOf(s.opened(w)), nil
}

// mayReport dice si la cuenta puede hoy llevar el parte de ese proyecto a un chat: ser una persona (revocar el token de un
// agente o pararlo no lo apagaría), con la cuenta activa, con project.settings, que es lo que pide crear el webhook, y
// miembro, que es lo que pide leer el parte.
func (s *Service) mayReport(ctx context.Context, user, project uuid.UUID) (store.User, store.Project, bool, error) {
	u, err := s.q.GetUser(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, store.Project{}, false, nil
	} else if err != nil {
		return u, store.Project{}, false, err
	}
	p, err := s.q.GetProjectByID(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, p, false, nil
	} else if err != nil {
		return u, p, false, err
	}
	az, actor, res := authz.New(s.q), authz.ActorOf(u), authz.ProjectRes(p)
	d, err := az.Decide(ctx, actor, authz.ProjectSettings, res)
	if err != nil {
		return u, p, false, err
	}
	if !actor.IsHuman() || !d.Allowed {
		return u, p, false, nil
	}
	may, err := az.Membership(ctx, actor, res)
	return u, p, may, err
}

func (s *Service) dailyOff(ctx context.Context, id uuid.UUID) error {
	_, err := s.q.SetWebhookDaily(ctx, store.SetWebhookDailyParams{ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

// SendDaily encola el parte de cada webhook al que le llegó su hora y devuelve cuántos. Repetirlo el mismo día no repite
// nada; el que no se pudo armar se reintenta en la pasada siguiente.
func (s *Service) SendDaily(ctx context.Context, now time.Time) (int, error) {
	if s.Counts == nil {
		return 0, nil
	}
	sent, after := 0, uuid.Nil
	for {
		rows, err := s.q.ListDailyWebhooks(ctx, store.ListDailyWebhooksParams{After: after, MaxRows: dailyBatch})
		if err != nil {
			return sent, err
		}
		for _, w := range rows {
			if err := ctx.Err(); err != nil {
				return sent, err
			}
			after = w.ID
			out, err := s.daily(rls.WithOrg(ctx, w.OrgID), w, now)
			if err != nil {
				slog.Warn("webhooks: no se pudo armar el parte diario", "webhook", w.ID, "error", err)
				continue
			}
			if out {
				sent++
			}
		}
		if len(rows) < dailyBatch {
			return sent, nil
		}
	}
}

// daily atiende un webhook; true si encoló su parte.
func (s *Service) daily(ctx context.Context, w store.Webhook, now time.Time) (bool, error) {
	if w.ProjectID == nil || w.DailyBy == nil || w.DailyHour == nil {
		return false, s.dailyOff(ctx, w.ID)
	}
	u, p, may, err := s.mayReport(ctx, *w.DailyBy, *w.ProjectID)
	if err != nil {
		return false, err
	}
	d, loc, err := CheckDaily(true, w.Format, Daily{Hour: int(*w.DailyHour), Zone: w.DailyZone})
	if !may || errors.Is(err, ErrDailyScope) {
		return false, s.dailyOff(ctx, w.ID)
	} else if err != nil {
		return false, err
	}
	if p.ArchivedAt.Valid || p.QuarantinedAt.Valid || p.RestoreClosedAt.Valid || p.JigdUnlinkedName != nil {
		return false, nil
	}
	local := now.In(loc)
	day := local.Format("2006-01-02")
	if local.Hour() < d.Hour || w.DailyDay == day {
		return false, nil
	}
	since := now.Add(-24 * time.Hour)
	if w.DailyAt.Valid {
		since = w.DailyAt.Time
	}
	if oldest := now.Add(-dailyMaxWindow); since.Before(oldest) {
		since = oldest
	}
	f, err := s.Counts(ctx, authz.ActorOf(u), p, since, now)
	if err != nil {
		return false, err
	}
	if !f.Happened && f.Partial { // quizá pasó algo que no se pudo leer: otra pasada
		return false, nil
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return false, err
	}
	env := s.envelope(DailyReport, org, &p, "", map[string]any{
		"landed": f.Landed, "reverted": f.Reverted, "red": f.Red, "red_open": f.RedOpen, "stuck": f.Stuck, "waiting": f.Waiting,
		"partial": f.Partial, "url": s.ProjectURL(org, p, "/enjambre/parte?since="+since.UTC().Format(time.RFC3339)),
		"swarm_url": s.ProjectURL(org, p, "/enjambre"),
	})
	eventID := uuid.NewSHA1(w.ID, []byte("parte:"+day))
	env.ID = eventID.String()
	raw, err := json.Marshal(env)
	if err != nil {
		return false, err
	}
	out := false
	err = s.atomic(ctx, func(ctx context.Context) error {
		n, err := s.q.ClaimWebhookDaily(ctx, store.ClaimWebhookDailyParams{ID: w.ID, Day: day, At: pgtype.Timestamptz{Time: now, Valid: true}})
		if err != nil || n == 0 || !f.Happened {
			return err
		}
		if done, err := s.q.DeliveryExists(ctx, store.DeliveryExistsParams{WebhookID: w.ID, EventID: eventID}); err != nil || done {
			return err
		}
		row, err := s.q.InsertDelivery(ctx, store.InsertDeliveryParams{WebhookID: w.ID, EventID: eventID, EventType: DailyReport, Payload: raw, ProjectID: &p.ID})
		if err != nil {
			return err
		}
		s.enqueue(ctx, w.ID, row.ID)
		out = true
		return nil
	})
	return out && err == nil, err
}

// summarizeDaily es el mensaje del parte: las cifras y, si hay algo pendiente, dónde verlo.
func summarizeDaily(s *Summary, where string, d map[string]any) {
	s.Title = "Parte diario de " + where
	still, _ := d["red_open"].(bool)
	red := str(d, "red")
	if still {
		red += " (sigue en rojo)"
		s.Severity = "warn"
	}
	s.Detail = fmt.Sprintf("Entrados: %s · Revertidos: %s · Tronco en rojo: %s · Atascos: %s · Esperan a una persona: %s",
		str(d, "landed"), str(d, "reverted"), red, str(d, "stuck"), str(d, "waiting"))
	if url := str(d, "swarm_url"); url != "" && (str(d, "stuck") != "0" || str(d, "waiting") != "0") {
		s.Detail += "\nLo atascado y lo que espera: " + url
	}
	if partial, _ := d["partial"].(bool); partial {
		s.Detail += "\nNo se pudo leer todo: las cifras pueden quedarse cortas."
	}
}
