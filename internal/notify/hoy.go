package notify

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // la hora va en la zona de cada persona, también en una imagen sin zonas

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// El correo de «Hoy» (docs/diseno/RESUMEN-DEL-DIA.md), diario o semanal: apagado por defecto, con su baja, a la hora y de los
// proyectos que pida cada persona. Quién lo arma es la capa web: lo que se guarda en «Para mirar» lleva solo cifras y nombres;
// el detalle (motivos, lo atascado, el gasto) va únicamente en el correo y se arma al enviarlo.

// Cada cuánto llega el correo de «Hoy».
const (
	EveryNever = "nunca"
	EveryDay   = "dia"
	EveryWeek  = "semana"
)

// DayFrequency dice la frecuencia guardada.
func DayFrequency(on, weekly bool) string {
	switch {
	case !on:
		return EveryNever
	case weekly:
		return EveryWeek
	}
	return EveryDay
}

// SetDayFrequency guarda la frecuencia; false: no es una de las tres y no se guardó nada.
func SetDayFrequency(ctx context.Context, q store.Querier, user uuid.UUID, every string) (bool, error) {
	if every != EveryNever && every != EveryDay && every != EveryWeek {
		return false, nil
	}
	return true, q.SetDailySummary(ctx, store.SetDailySummaryParams{UserID: user, Enabled: every != EveryNever, Weekly: every == EveryWeek})
}

// DayDefaultHour es la hora de quien no eligió otra, en UTC si tampoco eligió zona.
const DayDefaultHour = 12

// DayMaxProjects son los proyectos que se pueden elegir.
const DayMaxProjects = 100

var (
	// ErrDayHour es una hora que no existe.
	ErrDayHour = errors.New("la hora va de 0 a 23")
	// ErrDayZone es una zona horaria que no se conoce.
	ErrDayZone = errors.New("la zona horaria va como «America/Bogota», «Europe/Madrid» o «UTC»")
)

// DaySchedule es a qué hora llega el correo, en qué zona y de qué proyectos.
type DaySchedule struct {
	Hour     int
	Zone     string
	Projects []uuid.UUID // vacío: todos los suyos
}

// DefaultDaySchedule es el de quien no eligió nada.
func DefaultDaySchedule() DaySchedule { return DaySchedule{Hour: DayDefaultHour, Zone: "UTC"} }

func dayLocation(zone string) (*time.Location, error) {
	// «Local» sería la zona del servidor, que quien lo escribe no conoce.
	if zone == "" || zone == "Local" || len(zone) > 64 {
		return nil, ErrDayZone
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, ErrDayZone
	}
	return loc, nil
}

// Check valida lo que escribió la persona.
func (s DaySchedule) Check() error {
	if s.Hour < 0 || s.Hour > 23 {
		return ErrDayHour
	}
	_, err := dayLocation(s.Zone)
	return err
}

// Due dice el día (o la semana) que es para la persona a esa hora y si ya pasó la que pidió.
func (s DaySchedule) Due(now time.Time, weekly bool) (period string, due bool) {
	loc, err := dayLocation(s.Zone)
	if err != nil {
		loc = time.UTC
	}
	local := now.In(loc)
	period = local.Format("2006-01-02")
	if weekly {
		year, week := local.ISOWeek()
		period = fmt.Sprintf("%d-W%02d", year, week)
	}
	return period, local.Hour() >= s.Hour
}

// DaySettings es cada cuánto, a qué hora y de qué le llega a user.
func DaySettings(ctx context.Context, q store.Querier, user uuid.UUID) (string, DaySchedule, error) {
	p, err := q.GetPrefs(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return EveryNever, DefaultDaySchedule(), nil
	}
	if err != nil {
		return EveryNever, DefaultDaySchedule(), err
	}
	return DayFrequency(p.DailySummary, p.SummaryWeekly), DaySchedule{Hour: int(p.SummaryHour), Zone: p.SummaryTimezone, Projects: p.SummaryProjects}, nil
}

// SetDaySchedule guarda la hora, la zona y los proyectos, ya validados con Check.
func SetDaySchedule(ctx context.Context, q store.Querier, user uuid.UUID, s DaySchedule) error {
	if err := s.Check(); err != nil {
		return err
	}
	return q.SetSummarySchedule(ctx, store.SetSummaryScheduleParams{UserID: user, Hour: int16(s.Hour), Timezone: s.Zone, Projects: s.Projects})
}

// DayDigestKey es la clave de idempotencia del resumen de una persona en un día (AAAA-MM-DD, en su zona) o en una semana
// (AAAA-Wss).
func DayDigestKey(user uuid.UUID, day string) string { return "hoy:" + user.String() + ":" + day }

// DayMaxLines es cuántos agentes se listan; el resto se cuenta.
const DayMaxLines = 8

// DayCounts son las cifras del día.
type DayCounts struct {
	Changes, Reverted, Questions, Proposals, Pending int
	ToReview                                         int  // lo que espera su revisión (la cola de «Me toca revisar»)
	Week                                             bool // son los últimos siete días
	Partial                                          bool // hubo más de lo que se mira
	// Lo de «Mientras no mirabas» (internal/parte): cuánto le espera, cuántos proyectos estuvieron en rojo y cuánto hay
	// atascado. Las líneas de abajo van solo en el correo: llevan texto ajeno, ya en una línea cada uno, y el gasto.
	Waits, Reds, Stucks                          int
	Waiting, Changed, Reverts, Red, Stuck, Spend []string
	Ran, Deploys                                 []string // cuánto corrieron las pruebas y los despliegues, solo en el correo
	// Los anuncios de organizaciones de los que pidió aviso («org/app #4»).
	Announcements []string
	// Solo el semanal: lo que entró en tus proyectos, de quien sea, y las revisiones que te pidieron («org/app #4»).
	Landed  []DayProject
	Reviews []string
	// Las preguntas que siguieron sin respuesta: cuántas y sus líneas, que van solo en el correo.
	Proceeded  int
	Unanswered []string
	// Solo el semanal de quien mantiene: lo que espera su respuesta, por proyecto («org/app 3»).
	Awaiting []string
}

// DayProject es lo que entró en un proyecto.
type DayProject struct {
	Name    string
	Changes int
}

// DayLine es lo de un agente.
type DayLine struct {
	Agent             string
	Changes, Reverted int
	Projects          []string
}

// DayText arma el título y el cuerpo. Los agentes llegan por nombre: no se ordenan por cuánto hicieron.
func DayText(c DayCounts, lines []DayLine) (title, body string) {
	var parts []string
	add := func(n int, one, many string) {
		if n > 0 {
			parts = append(parts, plural(n, one, many))
		}
	}
	add(c.Waits, "cosa te espera", "cosas te esperan")
	landed := 0
	for _, p := range c.Landed {
		landed += p.Changes
	}
	add(landed, "cambio en tus proyectos", "cambios en tus proyectos")
	add(len(c.Reviews), "revisión te espera", "revisiones te esperan")
	if len(c.Reviews) == 0 { // el semanal ya las nombra
		add(c.ToReview, "cosa por revisar", "cosas por revisar")
	}
	add(c.Changes, "cambio de tus agentes", "cambios de tus agentes")
	add(c.Reverted, "revertido", "revertidos")
	add(c.Reds, "proyecto en rojo", "proyectos en rojo")
	add(c.Stucks, "atasco", "atascos")
	if c.Waits == 0 { // si no, las preguntas ya van contadas en lo que le espera
		add(c.Questions, "pregunta sin responder", "preguntas sin responder")
	}
	add(c.Proceeded, "pregunta que siguió sin respuesta", "preguntas que siguieron sin respuesta")
	add(c.Proposals, "propuesta abierta", "propuestas abiertas")
	add(c.Pending, "aviso sin ver", "avisos sin ver")
	add(len(c.Announcements), "anuncio de una organización", "anuncios de organizaciones")
	title = "Hoy: "
	if c.Week {
		title = "Esta semana: "
	}
	if len(parts) == 0 {
		parts = []string{"hubo actividad"}
	}
	title += strings.Join(parts, ", ")
	var b strings.Builder
	section := func(head string, size int, line func(int) string) {
		if size == 0 {
			return
		}
		b.WriteString(head + "\n")
		for i := range min(size, DayMaxLines) {
			b.WriteString("• " + line(i) + "\n")
		}
		if size > DayMaxLines {
			b.WriteString("y " + strconv.Itoa(size-DayMaxLines) + " más.\n")
		}
	}
	list := func(head string, items []string) { section(head, len(items), func(i int) string { return items[i] }) }
	// Primero lo que espera a la persona; luego lo que entró, lo revertido, lo rojo, lo atascado y el gasto.
	list("Te espera:", c.Waiting)
	list("Espera tu revisión:", c.Reviews)
	if len(c.Awaiting) > 0 {
		b.WriteString("Esperan tu respuesta desde hace más de una semana: " + strings.Join(c.Awaiting, ", ") + ".\n")
	}
	list("Siguieron sin respuesta (nadie lo aprobó):", c.Unanswered)
	section("Lo que entró en tus proyectos:", len(c.Landed), func(i int) string {
		return c.Landed[i].Name + ": " + plural(c.Landed[i].Changes, "cambio", "cambios")
	})
	list("Lo último que entró:", c.Changed)
	list("Revertido:", c.Reverts)
	list("El tronco en rojo:", c.Red)
	list("Atascado ahora:", c.Stuck)
	list("Despliegues:", c.Deploys)
	list("Pruebas y tareas que corrieron:", c.Ran)
	list("Gasto del enjambre:", c.Spend)
	list("Anuncios de organizaciones que sigues:", c.Announcements)
	if b.Len() > 0 && len(lines) > 0 {
		b.WriteString("Tus agentes:\n")
	}
	shown := lines
	if len(shown) > DayMaxLines {
		shown = shown[:DayMaxLines]
	}
	for _, l := range shown {
		b.WriteString("• " + l.Agent + ": " + plural(l.Changes, "cambio", "cambios"))
		if l.Reverted > 0 {
			b.WriteString(", " + plural(l.Reverted, "revertido", "revertidos"))
		}
		if len(l.Projects) > 0 {
			b.WriteString(" (" + strings.Join(l.Projects, ", ") + ")")
		}
		b.WriteString("\n")
	}
	if rest := len(lines) - len(shown); rest > 0 {
		b.WriteString("y " + plural(rest, "agente más", "agentes más") + ".\n")
	}
	if c.Partial {
		b.WriteString("Hubo demasiado para contarlo todo: las cifras son de una parte.\n")
	}
	return title, strings.TrimRight(b.String(), "\n")
}
