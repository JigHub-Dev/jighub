package parte

// La línea de tiempo del informe de un agente: por qué hizo tan poco. Junta, en orden, lo que ya se guarda (tronco, cola,
// preguntas, recados, avisos de paradas y atascos, auditoría de paradas y pausas, congelaciones y horario) y dice los ratos sin
// nada. No guarda nada ni inventa: lo que no se puede saber va en las notas. Cada dato lo ve quien ya lo veía en el informe.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/horario"
	"jighub/internal/mensaje"
	"jighub/internal/rls"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

// Las clases de renglón. Son los valores que da la API.
const (
	MomentLanded   = "landed"
	MomentReverted = "reverted"
	MomentTaken    = "queue_taken"
	MomentQueueEnd = "queue_ended"
	MomentQuestion = "question"
	MomentErrand   = "errand"
	MomentStuck    = "stuck"
	MomentBrake    = "brake"
	MomentResumed  = "resumed"
	MomentFreeze   = "freeze"
	MomentOffHours = "off_hours"
	MomentSilence  = "silence"
)

const (
	// tlQuiet es desde cuánto un rato sin nada se dice.
	tlQuiet = 30 * time.Minute
	// tlMax son los renglones que se enseñan (los más nuevos); tlRows, las filas que se leen de cada fuente.
	tlMax  = 300
	tlRows = 500
	// tlBack es cuánto antes del periodo se busca una parada o una pausa que siguiera puesta al empezar.
	tlBack = 90 * 24 * time.Hour
	// tlSame: la fila de la cola y el aviso de lo mismo se escriben casi a la vez.
	tlSame = time.Minute
)

// Los motivos de `agent.stopped` y `agent.resumed` (internal/webhooks, que no se puede importar desde aquí sin necesidad).
const (
	tlHalted   = "halted"
	tlBudget   = "budget"
	tlPerHour  = "per_hour"
	tlMaxFiles = "max_files"
	tlOffHours = "outside_hours"
	tlReverts  = "reverts"
)

// Moment es un renglón de la línea de tiempo. Text puede llevar lo que escribió otra persona o un agente.
type Moment struct {
	At      time.Time
	Until   time.Time // el final de un rato; cero: un momento, o un rato que sigue
	Kind    string
	Project string // «org/proyecto»; vacío: es de la cuenta, o un rato sin señales
	Text    string
	Path    string
}

// tlSpan es algo que lo frenaba: un rato (to cero: sigue) o, con point, un momento.
type tlSpan struct {
	from, to time.Time
	point    bool
	what     string
}

type tlBuild struct {
	per     Period
	moments []Moment
	signals []time.Time // cuándo se sabe que estaba ahí
	spans   []tlSpan
	notes   []string
}

func (t *tlBuild) inside(at time.Time) bool {
	return !at.IsZero() && !at.Before(t.per.Since) && !at.After(t.per.Until)
}

// add pone un momento del periodo.
func (t *tlBuild) add(m Moment) {
	if t.inside(m.At) {
		m.At = m.At.UTC()
		t.moments = append(t.moments, m)
	}
}

// signal anota que a esa hora el agente hizo algo.
func (t *tlBuild) signal(at time.Time) {
	if t.inside(at) {
		t.signals = append(t.signals, at.UTC())
	}
}

// stop es una parada de un momento.
func (t *tlBuild) stop(at time.Time, project, what, path string) {
	if !t.inside(at) {
		return
	}
	t.add(Moment{At: at, Kind: MomentBrake, Project: project, Text: what, Path: path})
	if project != "" {
		what += " (" + project + ")"
	}
	t.spans = append(t.spans, tlSpan{from: at, to: at, point: true, what: what})
}

// lasting pone un rato (to cero: sigue) si toca el periodo; brakes: cuenta como freno de los huecos.
func (t *tlBuild) lasting(m Moment, brake string) {
	if m.At.After(t.per.Until) || !m.Until.IsZero() && m.Until.Before(t.per.Since) {
		return
	}
	m.At = m.At.UTC()
	if !m.Until.IsZero() {
		m.Until = m.Until.UTC()
	}
	t.moments = append(t.moments, m)
	if brake != "" {
		if m.Project != "" {
			brake += " (" + m.Project + ")"
		}
		t.spans = append(t.spans, tlSpan{from: m.At, to: m.Until, what: brake})
	}
}

// tlDur escribe cuánto es un rato.
func tlDur(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	switch {
	case m < 1:
		return "menos de 1 min"
	case m < 60:
		return strconv.Itoa(m) + " min"
	case m < 24*60:
		out := strconv.Itoa(m/60) + " h"
		if m%60 != 0 {
			out += " " + strconv.Itoa(m%60) + " min"
		}
		return out
	}
	out := strconv.Itoa(m/(24*60)) + " d"
	if h := m % (24 * 60) / 60; h != 0 {
		out += " " + strconv.Itoa(h) + " h"
	}
	return out
}

// tlRange dice «de 02:10 a 05:40 UTC», con las fechas si no son del mismo día.
func tlRange(from, to time.Time) string {
	from, to = from.UTC(), to.UTC()
	layout := "15:04"
	if from.Format(time.DateOnly) != to.Format(time.DateOnly) {
		layout = "2006-01-02 15:04"
	}
	return "de " + from.Format(layout) + " a " + to.Format(layout) + " UTC"
}

// tlSilence es el renglón de un rato sin señales, con lo que lo frenaba entonces.
func (t *tlBuild) tlSilence(from, to time.Time) Moment {
	var why []string
	for _, x := range t.spans {
		var touches bool
		if x.point {
			touches = !x.from.Before(from.Add(-tlQuiet)) && !x.from.After(to)
		} else {
			touches = x.from.Before(to) && (x.to.IsZero() || x.to.After(from))
		}
		if touches && !slices.Contains(why, x.what) {
			why = append(why, x.what)
		}
	}
	text := "sin señales " + tlRange(from, to) + " (" + tlDur(to.Sub(from)) + ")"
	if len(why) == 0 {
		text += ". No se ve ningún freno en ese rato."
	} else {
		text += ". En ese rato: " + strings.Join(why, "; ") + "."
	}
	return Moment{At: from, Until: to, Kind: MomentSilence, Text: text}
}

// finish añade los huecos, ordena de lo más viejo a lo más nuevo y recorta. looked dice si se miró algún proyecto: sin
// ninguno no hay con qué decir que hubo silencio.
func (t *tlBuild) finish(looked bool) ([]Moment, int) {
	if looked {
		slices.SortFunc(t.signals, func(a, b time.Time) int { return a.Compare(b) })
		prev := t.per.Since.UTC()
		var gaps []Moment
		for _, at := range append(t.signals, t.per.Until.UTC()) {
			if at.Sub(prev) >= tlQuiet {
				gaps = append(gaps, t.tlSilence(prev, at))
			}
			if at.After(prev) {
				prev = at
			}
		}
		t.moments = append(t.moments, gaps...)
	}
	slices.SortStableFunc(t.moments, func(a, b Moment) int { return a.At.Compare(b.At) })
	if more := len(t.moments) - tlMax; more > 0 {
		return t.moments[more:], more
	}
	return t.moments, 0
}

// tlAccount pone lo que es de la cuenta: paradas, pausas y horario. Solo para quien ve los frenos del informe.
func (s Sources) tlAccount(ctx context.Context, t *tlBuild, agent store.User) error {
	since := t.per.Since.Add(-tlBack)
	if agent.CreatedAt.Time.After(since) {
		since = agent.CreatedAt.Time
	}
	// La auditoría se aísla por organización y esto es de la cuenta: quién lo ve ya se comprobó.
	rows, err := s.Q.TimelineAgentAudit(rls.Maintenance(ctx, "línea de tiempo de un agente: sus paradas y pausas"), store.TimelineAgentAuditParams{
		Handle: agent.Handle, Actions: []string{audit.AgentHalted, audit.AgentUnhalted, audit.AgentPaused, audit.AgentUnpaused, audit.AgentResumed},
		Since: stamp(since), Until: stamp(t.per.Until), MaxRows: tlRows})
	if err != nil {
		return err
	}
	type open struct {
		on     bool
		from   time.Time
		reason string
	}
	var halt, pause open
	put := func(o *open, to time.Time, what string) {
		if !o.on {
			return
		}
		text := what
		if o.reason != "" {
			text += ": " + Line(o.reason)
		}
		if !to.IsZero() {
			text += " (" + tlDur(to.Sub(o.from)) + ")"
		}
		t.lasting(Moment{At: o.from, Until: to, Kind: MomentBrake, Text: text}, what)
		*o = open{}
	}
	start := func(o *open, at time.Time, reason string) {
		if !o.on {
			*o = open{on: true, from: at, reason: reason}
		}
	}
	for _, x := range slices.Backward(rows) {
		at := x.At.Time
		switch x.Action {
		case audit.AgentHalted:
			start(&halt, at, x.Reason)
		case audit.AgentUnhalted:
			put(&halt, at, "parado por una persona")
			t.add(Moment{At: at, Kind: MomentResumed, Text: "se le quitó la parada"})
		case audit.AgentPaused:
			start(&pause, at, x.Reason)
		case audit.AgentUnpaused:
			put(&pause, at, "en pausa")
			t.add(Moment{At: at, Kind: MomentResumed, Text: "se le quitó la pausa"})
		case audit.AgentResumed:
			t.add(Moment{At: at, Kind: MomentResumed, Text: "una persona le quitó el freno de un tope"})
		}
	}
	// Lo que sigue puesto, aunque la auditoría ya no llegue hasta cuando se puso.
	if agent.HaltedAt.Valid {
		start(&halt, agent.HaltedAt.Time, agent.HaltReason)
	}
	if agent.PausedAt.Valid {
		start(&pause, agent.PausedAt.Time, agent.PauseReason)
	}
	put(&halt, time.Time{}, "parado por una persona")
	put(&pause, time.Time{}, "en pausa")
	return s.tlSchedule(ctx, t, agent)
}

// tlSchedule pone los ratos fuera del horario que tiene puesto, desde que lo tiene así: los anteriores no se guardan.
func (s Sources) tlSchedule(ctx context.Context, t *tlBuild, agent store.User) error {
	row, err := s.Q.TimelineHours(ctx, agent.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		t.notes = append(t.notes, "Ahora no tiene horario puesto: si tuvo uno que se quitó, solo se sabe por las veces que lo frenó.")
		return nil
	}
	if err != nil {
		return err
	}
	sch := horario.Schedule{Zone: row.Timezone, Days: uint8(row.Days), From: int(row.FromMin), To: int(row.ToMin)}
	from := t.per.Since
	if set := row.UpdatedAt.Time; set.After(from) {
		from = set
		t.notes = append(t.notes, "El horario cambió el "+Stamp(set)+": antes de eso no se sabe cuál tenía.")
	}
	for from.Before(t.per.Until) {
		starts, stops, err := sch.Within(from, t.per.Until)
		if err != nil {
			t.notes = append(t.notes, "No se pudo leer su horario.")
			return nil
		}
		closedTo := starts
		if starts.IsZero() {
			closedTo = t.per.Until
		}
		if closedTo.Sub(from) >= time.Minute {
			t.lasting(Moment{At: from, Until: closedTo, Kind: MomentOffHours,
				Text: "fuera de su horario " + tlRange(from, closedTo) + " (se calcula con el horario puesto)"}, "fuera de su horario")
		}
		if starts.IsZero() || stops.IsZero() {
			return nil
		}
		from = stops
	}
	return nil
}

// tlData es lo que se lee de un aviso guardado.
type tlData struct {
	Number  int    `json:"number"`
	Agent   string `json:"agent"`
	AgentID string `json:"agent_id"`
	Reason  string `json:"reason"`
	Outcome string `json:"outcome"`
	Path    string `json:"path"`
	Tx      uint64 `json:"tx"`
}

// tlEnd dice en palabras cómo acabó una toma de la cola.
func tlEnd(how, issue string) string {
	switch how {
	case "terminada":
		return "terminó " + issue
	case "soltado", "released":
		return "soltó " + issue
	case "retirado", "taken_back":
		return "una persona le quitó " + issue
	case "caducado", "expired":
		return "se le acabó el plazo de " + issue
	case "revertido", "reverted":
		return issue + " volvió a la cola: su cambio se revirtió"
	case "relayed":
		return "dejó " + issue + " a medias para que otro siga"
	case "removed":
		return issue + " salió de la cola sin cerrarse"
	case "capped":
		return issue + " llegó a su tope de tokens o de tiempo"
	}
	return issue + ": " + how
}

// tlProject pone lo de un proyecto. member: la cola, las preguntas, los recados y los frenos del proyecto son de los miembros;
// manage: es él, quien responde por él o quien lo gestiona.
func (s Sources) tlProject(ctx context.Context, t *tlBuild, actor authz.Actor, agent store.User, p store.Project, name string, member, own, manage bool) error {
	since, until := stamp(t.per.Since), stamp(t.per.Until)
	base := "/" + name
	change := func(tx int64) string { return "@" + strconv.FormatInt(tx, 10) }

	lands, err := s.Q.ReportAgentChanges(ctx, store.ReportAgentChangesParams{ProjectID: p.ID, Agent: agent.ID, Since: since, Until: until, MaxRows: tlRows})
	if err != nil {
		return err
	}
	for _, c := range lands {
		t.add(Moment{At: c.LandedAt.Time, Kind: MomentLanded, Project: name, Text: "entró " + change(int64(c.Tx)) + ": " + Line(mensaje.Titulo(c.Motive)),
			Path: base + "/cambio/" + strconv.FormatInt(int64(c.Tx), 10)})
		t.signal(c.LandedAt.Time)
	}
	reverts, err := s.Q.ReportAgentReverts(ctx, store.ReportAgentRevertsParams{ProjectID: p.ID, Agent: agent.ID, Since: since, Until: until, MaxRows: tlRows})
	if err != nil {
		return err
	}
	for _, x := range reverts {
		t.add(Moment{At: x.LandedAt.Time, Kind: MomentReverted, Project: name,
			Text: "le revirtieron " + change(int64(x.OfTx)) + " con " + change(int64(x.Tx)) + ": " + Line(x.Why),
			Path: base + "/cambio/" + strconv.FormatInt(int64(x.Tx), 10)})
	}
	if !member {
		return nil
	}

	queue := !secciones.Off(p, secciones.Issues)
	// Las horas de las tomas y finales que ya salen por su fila, para no repetirlos con el aviso.
	taken, ended := map[int][]time.Time{}, map[int][]time.Time{}
	seen := func(m map[int][]time.Time, n int, at time.Time) bool {
		return slices.ContainsFunc(m[n], func(o time.Time) bool { return at.Sub(o).Abs() < tlSame })
	}
	titles := map[int]string{}
	issue := func(n int) string {
		out := "#" + strconv.Itoa(n)
		if title := titles[n]; title != "" {
			out += " " + title
		}
		return out
	}
	issuePath := func(n int) string { return base + "/issues/" + strconv.Itoa(n) }
	if queue {
		rows, err := s.Q.TimelineQueueRows(ctx, store.TimelineQueueRowsParams{ProjectID: p.ID, Agent: agent.ID, Since: since, Until: until, MaxRows: tlRows})
		if err != nil {
			return err
		}
		for _, x := range rows {
			n := int(x.Number)
			titles[n] = Line(x.Title)
			if x.TakenAt.Valid && !seen(taken, n, x.TakenAt.Time) {
				taken[n] = append(taken[n], x.TakenAt.Time)
				t.add(Moment{At: x.TakenAt.Time, Kind: MomentTaken, Project: name, Text: "tomó de la cola " + issue(n), Path: issuePath(n)})
				t.signal(x.TakenAt.Time)
			}
			if !x.EndedAt.Valid {
				continue
			}
			ended[n] = append(ended[n], x.EndedAt.Time)
			text := tlEnd(x.How, issue(n))
			if x.TakenAt.Valid {
				text += " (la tuvo " + tlDur(x.EndedAt.Time.Sub(x.TakenAt.Time)) + ")"
			}
			if x.Why != "" {
				text += ": " + Line(x.Why)
			}
			t.add(Moment{At: x.EndedAt.Time, Kind: MomentQueueEnd, Project: name, Text: text, Path: issuePath(n)})
			if x.How == "terminada" || x.How == "soltado" {
				t.signal(x.EndedAt.Time)
			}
		}
	}

	events, err := s.Q.TimelineEvents(ctx, store.TimelineEventsParams{ProjectID: p.ID, Agent: agent.ID, Handle: agent.Handle,
		Kinds: []string{"queue.taken", "queue.released", "queue.relayed", "queue.failed", "queue.removed", "queue.capped",
			"agent.stopped", "agent.resumed", "agent.stuck"},
		Since: stamp(t.per.Since.Add(-tlBack)), Until: until, MaxRows: tlRows})
	if err != nil {
		return err
	}
	var haltedFrom time.Time // el enjambre del proyecto parado
	halted := func(to time.Time, reason string) {
		if haltedFrom.IsZero() {
			return
		}
		text := "enjambre del proyecto parado por una persona"
		if reason != "" {
			text += ": " + Line(reason)
		}
		if !to.IsZero() {
			text += " (" + tlDur(to.Sub(haltedFrom)) + ")"
		}
		t.lasting(Moment{At: haltedFrom, Until: to, Kind: MomentBrake, Project: name, Text: text, Path: base + "/enjambre"}, "enjambre del proyecto parado")
		haltedFrom = time.Time{}
	}
	for _, e := range slices.Backward(events) {
		var d tlData
		if err := json.Unmarshal(e.Data, &d); err != nil {
			continue
		}
		at := e.CreatedAt.Time
		everyone := d.Agent == "" && d.AgentID == ""
		switch e.Kind {
		case "queue.taken":
			if queue && !seen(taken, d.Number, at) {
				t.add(Moment{At: at, Kind: MomentTaken, Project: name, Text: "tomó de la cola " + issue(d.Number), Path: issuePath(d.Number)})
				t.signal(at)
			}
		case "queue.released", "queue.relayed", "queue.failed", "queue.removed", "queue.capped":
			if !queue || seen(ended, d.Number, at) {
				continue
			}
			how := d.Outcome
			if e.Kind != "queue.released" && e.Kind != "queue.failed" {
				how = strings.TrimPrefix(e.Kind, "queue.")
			}
			t.add(Moment{At: at, Kind: MomentQueueEnd, Project: name, Text: tlEnd(how, issue(d.Number)), Path: issuePath(d.Number)})
			if how == "released" || how == "relayed" {
				t.signal(at)
			}
		case "agent.stopped":
			switch d.Reason {
			case tlHalted:
				if everyone && haltedFrom.IsZero() {
					haltedFrom = at
				}
			case tlBudget:
				what := "lo frenó el presupuesto de tokens"
				if everyone {
					what = "se agotó el presupuesto de tokens del proyecto"
				}
				t.stop(at, name, what, base+"/gasto")
			case tlReverts:
				t.stop(at, name, "la cola dejó de darle tareas: le revirtieron demasiados cambios", base+"/issues/cola")
			case tlPerHour, tlMaxFiles, tlOffHours:
				if !manage {
					continue
				}
				what := "intentó seguir fuera de su horario"
				switch d.Reason {
				case tlPerHour:
					what = "lo paró el tope de cambios por hora"
				case tlMaxFiles:
					what = "lo paró el tope de archivos por cambio"
					if d.Tx != 0 {
						what += " (" + change(int64(d.Tx)) + ")"
					}
				}
				t.stop(at, name, what, "")
				t.signal(at)
			}
		case "agent.resumed":
			switch {
			case d.Reason == tlHalted && everyone:
				halted(at, "")
				t.add(Moment{At: at, Kind: MomentResumed, Project: name, Text: "se reanudó el enjambre del proyecto"})
			case d.Reason == tlBudget:
				t.add(Moment{At: at, Kind: MomentResumed, Project: name, Text: "se levantó el freno del presupuesto de tokens", Path: base + "/gasto"})
			}
		case "agent.stuck":
			t.add(Moment{At: at, Kind: MomentStuck, Project: name, Text: "dijo que estaba atascado", Path: base + "/enjambre"})
			t.signal(at)
			if t.inside(at) {
				t.spans = append(t.spans, tlSpan{from: at, to: at, point: true, what: "había dicho que estaba atascado (" + name + ")"})
			}
		}
	}
	now, err := s.Q.GetProjectHalt(ctx, p.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// No está parado. Si queda un principio sin reanudación anotada, no se sabe hasta cuándo duró.
		if !haltedFrom.IsZero() {
			t.stop(haltedFrom, name, "se paró el enjambre del proyecto (no quedó anotado cuándo se reanudó)", base+"/enjambre")
		}
	case err != nil:
		return err
	default:
		if haltedFrom.IsZero() {
			haltedFrom = now.HaltedAt.Time
		}
		halted(time.Time{}, now.Reason)
	}

	freezes, err := s.Q.TimelineFreezes(ctx, store.TimelineFreezesParams{ProjectID: p.ID, Since: since, Until: until, MaxRows: tlRows})
	if err != nil {
		return err
	}
	for _, w := range freezes {
		scope, brake := "de todo el proyecto", "proyecto congelado"
		if w.Trunk != "" {
			scope = "del tronco «" + Line(w.Trunk) + "»"
			brake = ""
			if w.Trunk == "principal" {
				brake = "tronco principal congelado"
			}
		}
		t.lasting(Moment{At: w.StartsAt.Time, Until: w.StopsAt.Time, Kind: MomentFreeze, Project: name,
			Text: "congelación " + scope + " " + tlRange(w.StartsAt.Time, w.StopsAt.Time) + ": " + Line(w.Reason)}, brake)
	}
	if manage {
		blocked, err := s.Q.TimelineFreezeBlocked(rls.Maintenance(ctx, "línea de tiempo de un agente: congelaciones que lo frenaron"), store.TimelineFreezeBlockedParams{Agent: agent.ID, Action: audit.FreezeBlocked,
			Project: p.ID.String(), Since: since, Until: until, MaxRows: tlRows})
		if err != nil {
			return err
		}
		for _, at := range blocked {
			t.stop(at.Time, name, "una congelación le frenó una entrada", "")
			t.signal(at.Time)
		}
	}

	questions, err := s.Q.TimelineQuestions(ctx, store.TimelineQuestionsParams{ProjectID: p.ID, Agent: agent.ID, Since: since, Until: until, MaxRows: tlRows})
	if err != nil {
		return err
	}
	clock := time.Now()
	for _, q := range questions {
		text := "preguntó: " + Line(q.Question)
		if q.Blocked {
			text += " · se paró a esperar"
		}
		var closed time.Time
		switch {
		case q.State == "answered" && q.ClosedAt.Valid:
			closed = q.ClosedAt.Time
			text += " · contestada a las " + tlDur(closed.Sub(q.CreatedAt.Time)) + " de preguntar"
		case q.State == "withdrawn" && q.ClosedAt.Valid:
			closed = q.ClosedAt.Time
			text += " · retirada a las " + tlDur(closed.Sub(q.CreatedAt.Time)) + " de preguntar"
		case q.State == "expired" || !q.ExpiresAt.Time.After(clock):
			closed = q.ExpiresAt.Time
			text += " · venció sin respuesta tras " + tlDur(closed.Sub(q.CreatedAt.Time))
		default:
			text += " · sin respuesta todavía (lleva " + tlDur(clock.Sub(q.CreatedAt.Time)) + ")"
		}
		brake := ""
		if q.Blocked {
			brake = "esperaba la respuesta a una pregunta"
		}
		t.lasting(Moment{At: q.CreatedAt.Time, Until: closed, Kind: MomentQuestion, Project: name, Text: text, Path: base + "/preguntas"}, brake)
		t.signal(q.CreatedAt.Time)
	}

	errands, err := s.Q.TimelineErrands(ctx, store.TimelineErrandsParams{ProjectID: p.ID, Agent: agent.ID, Since: since, Until: until, MaxRows: tlRows})
	if err != nil {
		return err
	}
	// Como en la página de recados: quien lo mandó, quien responde por el agente, el agente y quien gestiona el proyecto.
	manages := s.Authz.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p))
	for _, x := range errands {
		t.signal(x.DeliveredAt.Time)
		if !own && !manages && (x.Author == nil || *x.Author != actor.ID) {
			continue
		}
		text := Line(x.AuthorName) + " le mandó un recado: " + Line(x.Body)
		switch {
		case x.ReadAt.Valid:
			text += " · acusó recibo a las " + tlDur(x.ReadAt.Time.Sub(x.CreatedAt.Time))
			t.signal(x.ReadAt.Time)
		case x.DeliveredAt.Valid:
			text += " · entregado el " + Stamp(x.DeliveredAt.Time) + ", sin acuse"
		default:
			text += " · no le había llegado"
		}
		t.add(Moment{At: x.CreatedAt.Time, Kind: MomentErrand, Project: name, Text: text, Path: base + "/enjambre/recados"})
	}

	stuck, err := s.Q.TimelineStuckNow(ctx, store.TimelineStuckNowParams{ProjectID: p.ID, Agent: agent.ID, Now: stamp(clock), MaxRows: maxRuns})
	if err != nil {
		return err
	}
	for _, x := range stuck {
		if x.Line == "" {
			continue
		}
		t.add(Moment{At: t.per.Until, Kind: MomentStuck, Project: name, Path: base + "/enjambre",
			Text: "sigue diciendo que está atascado desde el " + Stamp(x.StuckSince.Time) + ": " + Line(x.Line)})
	}

	signals, err := s.Q.TimelineSignals(ctx, store.TimelineSignalsParams{ProjectID: p.ID, Agent: agent.ID, Since: since, Until: until, MaxRows: tlRows})
	if err != nil {
		return err
	}
	for _, at := range signals {
		t.signal(at.Time)
	}
	return nil
}

// tlNotes son las cosas que la línea no puede saber, o que quien lee no ve.
func tlNotes(t *tlBuild, manage, outsider bool, omitted int) []string {
	out := []string{
		"«Sin señales» es que jighub no guardó nada suyo en 30 minutos o más, no que no trabajara: editar y compilar en su carpeta, consultar y renovar una toma de la cola no quedan anotados.",
		"De un presupuesto o un tope se sabe cuándo lo paró, no siempre cuándo volvió a poder. De un atasco, cuándo lo dijo, no cuándo se le pasó.",
		"Del gasto de tokens y de la línea de avance solo se guarda la hora de lo último.",
	}
	if !manage {
		out = append(out, "Sus paradas, pausas, topes y horario solo los ven él y quien responde por él o lo gestiona: aquí no salen.")
	}
	if outsider {
		out = append(out, "En los proyectos de los que no eres miembro solo salen los cambios: la cola, las preguntas, los recados y los frenos del proyecto son de los miembros.")
	}
	if omitted > 0 {
		out = append(out, "Los huecos no cuentan los proyectos que quedaron sin mirar.")
	}
	return append(out, t.notes...)
}
