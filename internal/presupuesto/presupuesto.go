// Package presupuesto es el presupuesto de tokens por proyecto y por agente (docs/diseno/PRESUPUESTO-DE-TOKENS.md): avisa al
// acercarse y, al llegar, pone un freno que solo levanta una persona. Frenado, un agente no toma tareas, no propone, no entra
// cambios ni lanza tareas; leer y preguntar siguen igual.
//
// El gasto lo declara la máquina que gasta (agent_token_usage): es un freno cooperativo, no alcanza a quien no declara. El freno
// puesto se guarda, así que borrar o rebajar lo ya enviado no lo levanta, y tampoco que empiece otro periodo.
//
// Quién puede poner, quitar o levantar (authz.ProjectSettings y ser una persona) lo comprueba quien llama.
package presupuesto

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
)

// Los periodos, contados en UTC: el día, la semana desde el lunes y el mes natural.
const (
	Day   = "day"
	Week  = "week"
	Month = "month"
)

const (
	// MaxTokens es lo más que admite un presupuesto.
	MaxTokens = 1_000_000_000_000_000
	// DefaultWarn es el porcentaje en el que se avisa si no se dice otro.
	DefaultWarn = 80
)

// ErrRange: un valor fuera de lo admitido.
var ErrRange = idioma.NuevoError(textos.EnjambrePartePresuRango)

// Braked es el rechazo por un freno puesto. Reason dice qué pasó y quién lo levanta.
type Braked struct{ Reason string }

func (b *Braked) Error() string { return b.Reason }

// Bounds es el periodo de `period` que contiene a t: [start, end), a medianoche UTC.
func Bounds(period string, t time.Time) (start, end time.Time) {
	t = t.UTC()
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	switch period {
	case Week:
		start = day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
		return start, start.AddDate(0, 0, 7)
	case Month:
		start = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, 1, 0)
	}
	return day, day.AddDate(0, 0, 1)
}

// enEspanol es para lo que leen la API y los agentes.
var enEspanol = idioma.Con(context.Background(), "es")

// PeriodName es el periodo como se lee: «por día». Para la API; la web usa PeriodNameIn.
func PeriodName(period string) string { return PeriodNameIn(enEspanol, period) }

// PeriodNameIn es PeriodName en el idioma de ctx.
func PeriodNameIn(ctx context.Context, period string) string {
	switch period {
	case Week:
		return textos.EnjambrePartePorSemana.T(ctx)
	case Month:
		return textos.EnjambrePartePorMes.T(ctx)
	}
	return textos.EnjambrePartePorDia.T(ctx)
}

// Count escribe una cifra con los miles separados: 1.234.567.
func Count(n int64) string {
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, d := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(d)
	}
	return b.String()
}

// Publisher avisa; lo cumple *notify.Hub.
type Publisher interface {
	Publish(ctx context.Context, ev notify.Event) (bool, error)
}

// Service pone, mira y levanta presupuestos.
type Service struct {
	Q store.Querier
	// Hub avisa; sin él se frena igual, sin avisar.
	Hub Publisher
	// Maintainers son las personas que pueden levantar el freno de un proyecto (notify.Maintainers).
	Maintainers func(ctx context.Context, p store.Project) ([]uuid.UUID, error)
	Now         func() time.Time
	// OnStop se llama una vez por freno puesto (webhooks).
	OnStop func(ctx context.Context, p store.Project, b store.TokenBudget)
}

// Clock es la hora del servicio (Now en las pruebas).
func (s *Service) Clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func maintenance(ctx context.Context) context.Context {
	return rls.Maintenance(ctx, "presupuesto de tokens: se comprueba aunque quien pide no vea la organización") // idioma: no (va al registro)
}

func stamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func date(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

// Input es un presupuesto como se pide. Agent nil es el de todo el proyecto.
type Input struct {
	Agent       *uuid.UUID
	Period      string
	Tokens      int64
	WarnPercent int
}

// State es un presupuesto y cómo va en el periodo de ahora.
type State struct {
	ID          uuid.UUID
	Agent       *uuid.UUID // nil: el de todo el proyecto
	Handle      string     // del agente
	Period      string
	Tokens      int64
	WarnPercent int
	Used        int64 // lo que cuenta en este periodo: sin lo anterior al último levantamiento
	Start, End  time.Time
	StoppedAt   time.Time // cero: sin freno
	Reason      string    // por qué está frenado
	stop        *stop     // para Why
}

// Stopped dice si tiene el freno puesto.
func (s State) Stopped() bool { return !s.StoppedAt.IsZero() }

// Remaining es lo que queda antes del freno.
func (s State) Remaining() int64 {
	if s.Stopped() || s.Used >= s.Tokens {
		return 0
	}
	return s.Tokens - s.Used
}

// Warning dice que pasó el umbral de aviso.
func (s State) Warning() bool { return s.Used >= warnAt(s.Tokens, s.WarnPercent) }

// Percent es cuánto lleva gastado, de 0 a 100.
func (s State) Percent() int {
	if s.Stopped() || s.Used >= s.Tokens {
		return 100
	}
	return int(float64(s.Used) / float64(s.Tokens) * 100)
}

// Applies dice si este presupuesto frena a esa cuenta: solo a agentes, el del proyecto a todos y el suyo a cada uno.
func (s State) Applies(actor authz.Actor) bool {
	return actor.Kind == "agent" && (s.Agent == nil || *s.Agent == actor.ID)
}

// warnAt es la cifra desde la que se avisa; sin desbordar con presupuestos enormes.
func warnAt(tokens int64, percent int) int64 {
	p := int64(percent)
	return tokens/100*p + (tokens%100*p+99)/100
}

// used es lo anotado en el periodo, menos lo que se dio por visto al levantar el freno en ese mismo periodo.
func (s *Service) used(ctx context.Context, b store.TokenBudget, start, end time.Time) (raw, counted int64, err error) {
	raw, err = s.Q.TokenBudgetUsed(ctx, store.TokenBudgetUsedParams{ProjectID: b.ProjectID, Since: date(start), Until: date(end), AccountID: b.AccountID})
	if err != nil {
		return 0, 0, err
	}
	counted = raw
	if b.FloorPeriod.Valid && b.FloorPeriod.Time.Equal(start) {
		counted = max(0, raw-b.FloorTokens)
	}
	return raw, counted, nil
}

// List son los presupuestos del proyecto con lo gastado en su periodo de ahora.
func (s *Service) List(ctx context.Context, p store.Project) ([]State, error) {
	ctx = maintenance(ctx)
	rows, err := s.Q.ListTokenBudgets(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	now := s.Clock()
	// Lo gastado de todos, en una ida: hay un presupuesto por agente.
	used := make([]int64, len(rows))
	reads := make([]func(context.Context) error, len(rows))
	for i, r := range rows {
		start, end := Bounds(r.Period, now)
		b := store.TokenBudget{ProjectID: r.ProjectID, AccountID: r.AccountID, FloorPeriod: r.FloorPeriod, FloorTokens: r.FloorTokens}
		reads[i] = func(ctx context.Context) (err error) {
			_, used[i], err = s.used(ctx, b, start, end)
			return err
		}
	}
	if err := db.Juntas(ctx, reads...); err != nil {
		return nil, err
	}
	out := make([]State, 0, len(rows))
	for i, r := range rows {
		start, end := Bounds(r.Period, now)
		st := State{ID: r.ID, Agent: r.AccountID, Handle: r.Handle, Period: r.Period, Tokens: r.Tokens, WarnPercent: int(r.WarnPercent),
			Used: used[i], Start: start, End: end}
		if r.StoppedAt.Valid {
			st.StoppedAt = r.StoppedAt.Time
			st.stop = &stop{p.Slug, r.AccountID != nil, r.StoppedUsed, r.StoppedLimit, r.StoppedPeriod}
			st.Reason = st.stop.text(enEspanol)
		}
		out = append(out, st)
	}
	return out, nil
}

// stop es lo que hace falta para escribir el porqué de un freno en otro idioma.
type stop struct {
	project     string
	agent       bool
	used, limit int64
	period      string
}

func (x stop) text(ctx context.Context) string {
	who, blocked := textos.EnjambrePartePresuProyectoLlego, textos.EnjambrePartePresuProyectoFreno
	if x.agent {
		who, blocked = textos.EnjambrePartePresuAgenteLlego, textos.EnjambrePartePresuAgenteFreno
	}
	count := Count
	if idioma.Actual(ctx) != idioma.ES {
		count = func(n int64) string { return idioma.Numero(ctx, int(n)) }
	}
	return who.T(ctx, x.project) + " " + textos.EnjambrePartePresuCifras.T(ctx, count(x.used), count(x.limit), PeriodNameIn(ctx, x.period)) +
		". " + blocked.T(ctx)
}

// reason es el porqué en español, el que leen los agentes.
func reason(project string, agent bool, used, limit int64, period string) string {
	return stop{project, agent, used, limit, period}.text(enEspanol)
}

// Why es Reason en el idioma de ctx.
func (s State) Why(ctx context.Context) string {
	if s.stop == nil {
		return s.Reason
	}
	return s.stop.text(ctx)
}

// Check devuelve *Braked si hay un freno puesto que alcanza a ese agente en el proyecto. Con agent nil (quien pide con el
// token de una persona dando un nombre sin cuenta) solo mira el del proyecto. No escribe.
func (s *Service) Check(ctx context.Context, project uuid.UUID, agent *uuid.UUID) error {
	rows, err := s.Q.StoppedTokenBudgets(maintenance(ctx), store.StoppedTokenBudgetsParams{ProjectID: project, AccountID: agent})
	if err != nil || len(rows) == 0 {
		return err
	}
	r := rows[0]
	return &Braked{Reason: reason(r.ProjectSlug, r.AccountID != nil, r.StoppedUsed, r.StoppedLimit, r.StoppedPeriod)}
}

// Freno es la regla de la puerta de entrada (tokens.Exchanger.Frenos).
func (s *Service) Freno() tokens.Freno {
	return func(ctx context.Context, actor authz.Actor, p store.Project, _ time.Time) (*tokens.Veto, error) {
		if actor.Kind != "agent" {
			return nil, nil
		}
		err := s.Check(ctx, p.ID, &actor.ID)
		var braked *Braked
		if errors.As(err, &braked) {
			return &tokens.Veto{Motivo: braked.Reason}, nil
		}
		return nil, err
	}
}

// Save pone o cambia el presupuesto del proyecto o de un agente. Si lo gastado en el periodo ya llega, frena en el acto.
// Subirlo no levanta un freno puesto.
func (s *Service) Save(ctx context.Context, p store.Project, by uuid.UUID, in Input) error {
	if in.WarnPercent == 0 {
		in.WarnPercent = DefaultWarn
	}
	if in.Period != Day && in.Period != Week && in.Period != Month || in.Tokens < 1 || in.Tokens > MaxTokens || in.WarnPercent < 1 || in.WarnPercent > 100 {
		return ErrRange
	}
	now := s.Clock()
	b, err := s.Q.PutTokenBudget(ctx, store.PutTokenBudgetParams{ProjectID: p.ID, AccountID: in.Agent, Period: in.Period, Tokens: in.Tokens,
		WarnPercent: int32(in.WarnPercent), SetBy: by, Now: stamp(now)})
	if err != nil {
		return err
	}
	s.look(ctx, p, b, []time.Time{now})
	return nil
}

// Remove quita un presupuesto, y con él su freno.
func (s *Service) Remove(ctx context.Context, p store.Project, id uuid.UUID) (bool, error) {
	n, err := s.Q.DeleteTokenBudget(ctx, store.DeleteTokenBudgetParams{ID: id, ProjectID: p.ID})
	return n > 0, err
}

// Lift levanta el freno. Si el presupuesto sigue lleno, lo gastado hasta ahora en este periodo deja de contar; si se subió por
// encima de lo gastado, se sigue contando sobre el total. false: no había freno.
func (s *Service) Lift(ctx context.Context, p store.Project, id uuid.UUID) (bool, error) {
	b, err := s.Q.GetTokenBudget(ctx, store.GetTokenBudgetParams{ID: id, ProjectID: p.ID})
	if err != nil {
		return false, err
	}
	now := s.Clock()
	start, end := Bounds(b.Period, now)
	raw, counted, err := s.used(ctx, b, start, end)
	if err != nil {
		return false, err
	}
	floor, tokens := b.FloorPeriod, b.FloorTokens
	if counted >= b.Tokens {
		floor, tokens = date(start), raw
	}
	n, err := s.Q.LiftTokenBudget(ctx, store.LiftTokenBudgetParams{Now: stamp(now), FloorPeriod: floor, FloorTokens: tokens, ID: id, ProjectID: p.ID})
	if err == nil && n > 0 {
		s.closeNotices(ctx, p, b)
	}
	return n > 0, err
}

// closeNotices cierra los avisos de un freno ya levantado. Ya está levantado: si no se puede, solo quedan en «Avisos».
func (s *Service) closeNotices(ctx context.Context, p store.Project, b store.TokenBudget) {
	var subject string
	var err error
	if b.AccountID != nil {
		var agent store.User
		agent, err = s.Q.GetUser(ctx, *b.AccountID)
		subject = agent.Handle
	} else {
		var org store.Organization
		org, err = s.Q.GetOrg(ctx, p.OrgID)
		subject = org.Slug + "/" + p.Slug
	}
	if err == nil {
		err = s.Q.DoneAskNotices(ctx, store.DoneAskNoticesParams{Kind: string(notify.KindBudget), Subject: subject, ProjectID: &p.ID})
	}
	if err != nil {
		slog.WarnContext(ctx, "presupuesto: no se cerraron los avisos del freno", "proyecto", p.Slug, "error", err)
	}
}

// Reported mira, tras un envío de gasto, los presupuestos que alcanza: el del proyecto y el de la cuenta que lo mandó. days
// son los días anotados. Solo cuentan los de ayer a mañana (la hora es la de la máquina): importar historia vieja no frena.
// No devuelve error: el gasto ya quedó guardado.
func (s *Service) Reported(ctx context.Context, p store.Project, account uuid.UUID, days []time.Time) {
	now := s.Clock().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var recent []time.Time
	for _, d := range days {
		if !d.Before(today.AddDate(0, 0, -1)) && !d.After(today.AddDate(0, 0, 1)) {
			recent = append(recent, d)
		}
	}
	if len(recent) == 0 {
		return
	}
	rows, err := s.Q.ListTokenBudgets(maintenance(ctx), p.ID)
	if err != nil {
		slog.WarnContext(ctx, "presupuesto: no se pudo comprobar", "proyecto", p.Slug, "error", err)
		return
	}
	for _, r := range rows {
		if r.AccountID != nil && *r.AccountID != account {
			continue
		}
		s.look(ctx, p, store.TokenBudget{ID: r.ID, ProjectID: r.ProjectID, AccountID: r.AccountID, Period: r.Period, Tokens: r.Tokens,
			WarnPercent: r.WarnPercent, Since: r.Since, FloorPeriod: r.FloorPeriod, FloorTokens: r.FloorTokens, StoppedAt: r.StoppedAt}, recent)
	}
}

// look mira los periodos de esos días: pone el freno si alguno se llenó, o avisa si pasó el umbral.
func (s *Service) look(ctx context.Context, p store.Project, b store.TokenBudget, days []time.Time) {
	if b.StoppedAt.Valid {
		return
	}
	ctx = maintenance(ctx)
	seen := map[time.Time]bool{}
	for _, d := range days {
		start, end := Bounds(b.Period, d)
		// Un periodo que acabó antes de que se pusiera el presupuesto, o de que se levantara su freno, ya no frena.
		if seen[start] || !end.After(b.Since.Time) {
			continue
		}
		seen[start] = true
		_, counted, err := s.used(ctx, b, start, end)
		if err != nil {
			slog.WarnContext(ctx, "presupuesto: no se pudo sumar el gasto", "proyecto", p.Slug, "error", err)
			return
		}
		switch {
		case counted >= b.Tokens:
			n, err := s.Q.StopTokenBudget(ctx, store.StopTokenBudgetParams{Now: stamp(s.Clock()), Used: counted, ID: b.ID})
			if err != nil {
				slog.WarnContext(ctx, "presupuesto: no se pudo frenar", "proyecto", p.Slug, "error", err)
			} else if n > 0 {
				s.tell(ctx, p, b, "frenado", reason(p.Slug, b.AccountID != nil, counted, b.Tokens, b.Period), // idioma: no (aviso a varias personas: falta el idioma de cada una)
					"freno:"+strconv.FormatInt(s.Clock().UnixNano(), 10))
				if s.OnStop != nil {
					s.OnStop(ctx, p, b)
				}
			}
			return
		case counted >= warnAt(b.Tokens, int(b.WarnPercent)):
			s.tell(ctx, p, b, "cerca del tope", fmt.Sprintf("Van %s de %s tokens %s en «%s». Al llegar se frena a %s hasta que una persona lo levante.", // idioma: no (aviso a varias personas: falta el idioma de cada una)
				Count(counted), Count(b.Tokens), PeriodName(b.Period), p.Slug, map[bool]string{true: "este agente", false: "los agentes"}[b.AccountID != nil]), // idioma: no (aviso a varias personas: falta el idioma de cada una)
				"aviso:"+start.Format(time.DateOnly)+":"+strconv.FormatInt(b.Tokens, 10))
		}
	}
}

// tell avisa a quien puede levantar el freno y, si es el de un agente, a quien responde por él. La misma key avisa una vez.
func (s *Service) tell(ctx context.Context, p store.Project, b store.TokenBudget, what, body, key string) {
	if s.Hub == nil {
		return
	}
	warn := func(err error) {
		slog.WarnContext(ctx, "presupuesto: aviso sin publicar", "proyecto", p.Slug, "error", err)
	}
	org, err := s.Q.GetOrg(ctx, p.OrgID)
	if err != nil {
		warn(err)
		return
	}
	var to []uuid.UUID
	if s.Maintainers != nil {
		if to, err = s.Maintainers(ctx, p); err != nil {
			warn(err)
		}
	}
	name := org.Slug + "/" + p.Slug
	subject := name
	if b.AccountID != nil {
		agent, err := s.Q.GetUser(ctx, *b.AccountID)
		if err != nil {
			warn(err)
			return
		}
		subject, name = agent.Handle, agent.Handle+" en "+name // idioma: no (aviso a varias personas: falta el idioma de cada una)
		who, err := authz.Responsibles(ctx, s.Q, agent)
		if err != nil {
			warn(err)
		}
		for _, id := range who {
			if !slices.Contains(to, id) {
				to = append(to, id)
			}
		}
	}
	if len(to) == 0 {
		return
	}
	if _, err := s.Hub.Publish(ctx, notify.Event{Kind: notify.KindBudget, Targets: to, Actor: subject, Subject: subject,
		Title: "Presupuesto de tokens de " + name + ": " + what, Body: body, Href: "/" + org.Slug + "/" + p.Slug + "/gasto", Mail: notify.CatReply, // idioma: no (aviso a varias personas: falta el idioma de cada una)
		Key: "presupuesto:" + b.ID.String() + ":" + key}); err != nil {
		warn(err)
	}
}
