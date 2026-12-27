// Package horario dice cuándo puede trabajar un agente (docs/diseno/HORARIOS-DE-AGENTES.md): unos días de la semana y una
// franja de horas, en una zona horaria. Sin horario puede siempre. Se compara la hora de reloj de esa zona, así que el
// horario de verano no lo mueve: «de 9 a 17» sigue siendo de 9 a 17.
package horario

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // también en una imagen sin zonas

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Schedule es un horario. Days usa el bit de cada time.Weekday (el 0 es domingo); From y To son minutos desde las 00:00. Con
// To menor que From la franja cruza la medianoche y cuenta para el día en que empieza; iguales, es el día entero.
type Schedule struct {
	Zone     string
	Days     uint8
	From, To int
}

var (
	ErrZone = idioma.NuevoError(textos.EnjambreParteZonaDesconocida)
	ErrDays = idioma.NuevoError(textos.EnjambreParteMarcaUnDia)
	ErrTime = idioma.NuevoError(textos.EnjambreParteFormatoHoras)
)

// Parse valida lo que escribió una persona.
func Parse(zone string, days []time.Weekday, from, to string) (Schedule, error) {
	s := Schedule{Zone: strings.TrimSpace(zone)}
	if _, err := location(s.Zone); err != nil {
		return s, ErrZone
	}
	for _, d := range days {
		if d < time.Sunday || d > time.Saturday {
			return s, ErrDays
		}
		s.Days |= 1 << uint(d)
	}
	if s.Days == 0 {
		return s, ErrDays
	}
	var err error
	if s.From, err = minutes(from); err != nil {
		return s, err
	}
	s.To, err = minutes(to)
	return s, err
}

func location(zone string) (*time.Location, error) {
	// «Local» sería la zona del servidor, que quien lo escribe no conoce.
	if zone == "" || zone == "Local" || len(zone) > 64 {
		return nil, ErrZone
	}
	return time.LoadLocation(zone)
}

func minutes(v string) (int, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(v))
	if err != nil {
		return 0, ErrTime
	}
	return t.Hour()*60 + t.Minute(), nil
}

// Clock escribe unos minutos como «09:00».
func Clock(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

// Has dice si el día está marcado.
func (s Schedule) Has(d time.Weekday) bool { return s.Days&(1<<uint(d)) != 0 }

func (s Schedule) allows(t time.Time, loc *time.Location) bool {
	l := t.In(loc)
	m, d := l.Hour()*60+l.Minute(), l.Weekday()
	switch {
	case s.From == s.To:
		return s.Has(d)
	case s.From < s.To:
		return s.Has(d) && m >= s.From && m < s.To
	}
	return s.Has(d) && m >= s.From || s.Has((d+6)%7) && m < s.To
}

// Within dice qué parte de [from, to) cae en horario: cuándo empieza a poder (cero: en ningún momento) y, desde ahí, cuándo
// deja de poder (cero: puede hasta el final). Las dos horas van en la zona del horario.
func (s Schedule) Within(from, to time.Time) (starts, stops time.Time, err error) {
	loc, err := location(s.Zone)
	if err != nil {
		return starts, stops, fmt.Errorf("horario: zona %q: %w", s.Zone, err)
	}
	for m := from.Truncate(time.Minute); m.Before(to); m = m.Add(time.Minute) {
		switch ok := s.allows(m, loc); {
		case ok && starts.IsZero():
			starts = m.In(loc)
		case !ok && !starts.IsZero():
			return starts, m.In(loc), nil
		}
	}
	return starts, stops, nil
}

// next es el primer minuto posterior a t en que se puede. Recorre el reloj minuto a minuto: así un cambio de hora (la que se
// salta o la que se repite) sale bien sin casos aparte. Quince días cubren una franja que ese domingo cae en la hora saltada.
func (s Schedule) next(t time.Time, loc *time.Location) (time.Time, bool) {
	m := t.Truncate(time.Minute)
	for range 15 * 24 * 60 {
		m = m.Add(time.Minute)
		if s.allows(m, loc) {
			return m.In(loc), true
		}
	}
	return time.Time{}, false
}

var (
	dayNames   = [7]idioma.Texto{textos.EnjambreParteDiaDomingo, textos.EnjambreParteDiaLunes, textos.EnjambreParteDiaMartes, textos.EnjambreParteDiaMiercoles, textos.EnjambreParteDiaJueves, textos.EnjambreParteDiaViernes, textos.EnjambreParteDiaSabado}
	monthNames = [13]idioma.Texto{{}, textos.EnjambreParteMesEnero, textos.EnjambreParteMesFebrero, textos.EnjambreParteMesMarzo, textos.EnjambreParteMesAbril, textos.EnjambreParteMesMayo, textos.EnjambreParteMesJunio, textos.EnjambreParteMesJulio, textos.EnjambreParteMesAgosto, textos.EnjambreParteMesSeptiembre, textos.EnjambreParteMesOctubre, textos.EnjambreParteMesNoviembre, textos.EnjambreParteMesDiciembre}
)

// enEspanol es el contexto de lo que leen la API, la auditoría y los registros.
var enEspanol = idioma.Con(context.Background(), "es")

// DayName es el nombre del día en la web.
func DayName(ctx context.Context, d time.Weekday) string { return dayNames[d].T(ctx) }

// When escribe en español un instante en su zona: «lunes 4 de enero a las 09:00 (America/Bogota, UTC-05:00)».
func When(t time.Time) string { return WhenIn(enEspanol, t) }

// WhenIn es When en el idioma de ctx.
func WhenIn(ctx context.Context, t time.Time) string {
	date := textos.EnjambreParteFechaLarga.T(ctx, dayNames[t.Weekday()].T(ctx), t.Day(), monthNames[t.Month()].T(ctx))
	return textos.EnjambreParteFechaALas.T(ctx, date, t.Format("15:04"), t.Location().String()+", UTC"+t.Format("-07:00"))
}

// String resume el horario en español: «lunes, martes de 09:00 a 17:00 (America/Bogota)».
func (s Schedule) String() string { return s.Text(enEspanol) }

// Text es String en el idioma de ctx.
func (s Schedule) Text(ctx context.Context) string {
	var days []string
	for i := range 7 {
		if d := time.Weekday((i + 1) % 7); s.Has(d) { // de lunes a domingo
			days = append(days, DayName(ctx, d))
		}
	}
	hours := textos.EnjambreParteTodoElDia.T(ctx)
	if s.From != s.To {
		hours = textos.EnjambreParteDeHoraAHora.T(ctx, Clock(s.From), Clock(s.To))
	}
	return strings.Join(days, ", ") + " " + hours + " (" + s.Zone + ")"
}

// Closed dice que ahora está fuera de horario. Until es cuándo vuelve a poder, en la zona del horario.
type Closed struct{ Until time.Time }

func (c *Closed) Error() string { return c.Message(enEspanol) }

// Message es Error en el idioma de ctx, para la web.
func (c *Closed) Message(ctx context.Context) string {
	msg := textos.EnjambreParteFueraDelHorario.T(ctx)
	if !c.Until.IsZero() {
		msg += textos.EnjambreParteVuelveAPoder.T(ctx, WhenIn(ctx, c.Until))
	}
	return msg
}

// At devuelve nil si en `now` se puede trabajar.
func (s Schedule) At(now time.Time) (*Closed, error) {
	loc, err := location(s.Zone)
	if err != nil {
		return nil, fmt.Errorf("horario: zona %q: %w", s.Zone, err)
	}
	if s.allows(now, loc) {
		return nil, nil
	}
	until, _ := s.next(now, loc)
	return &Closed{Until: until}, nil
}

// Reader es lo que se lee de la base (lo cumple *store.Queries).
type Reader interface {
	AgentHoursGet(ctx context.Context, agentID uuid.UUID) (store.AgentHoursGetRow, error)
}

// Load devuelve el horario de una cuenta, o nil si no tiene (puede siempre).
func Load(ctx context.Context, q Reader, agent uuid.UUID) (*Schedule, error) {
	row, err := q.AgentHoursGet(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Schedule{Zone: row.Timezone, Days: uint8(row.Days), From: int(row.FromMin), To: int(row.ToMin)}, nil
}

// Check es Load seguido de At.
func Check(ctx context.Context, q Reader, agent uuid.UUID, now time.Time) (*Closed, error) {
	s, err := Load(ctx, q, agent)
	if err != nil || s == nil {
		return nil, err
	}
	return s.At(now)
}
