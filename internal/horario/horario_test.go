package horario_test

import (
	"testing"
	"time"

	"jighub/internal/horario"
)

func at(t *testing.T, v string) time.Time {
	t.Helper()
	out, err := time.Parse(time.RFC3339, v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func parse(t *testing.T, zone, from, to string, days ...time.Weekday) horario.Schedule {
	t.Helper()
	s, err := horario.Parse(zone, days, from, to)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// check: en `now` está cerrado hasta `until`; con until vacío, abierto.
func check(t *testing.T, s horario.Schedule, now, until string) {
	t.Helper()
	c, err := s.At(at(t, now))
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case until == "" && c != nil:
		t.Errorf("%s en %s: cerrado (%v), se esperaba abierto", s, now, c)
	case until != "" && c == nil:
		t.Errorf("%s en %s: abierto, se esperaba cerrado hasta %s", s, now, until)
	case until != "" && !c.Until.Equal(at(t, until)):
		t.Errorf("%s en %s: vuelve %s, se esperaba %s", s, now, c.Until.Format(time.RFC3339), until)
	}
}

func TestWorkWeekAndNight(t *testing.T) {
	week := parse(t, "America/Bogota", "09:00", "17:00", time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday)
	check(t, week, "2026-12-21T09:00:00-05:00", "") // lunes, al abrir
	check(t, week, "2026-12-21T16:59:59-05:00", "")
	check(t, week, "2026-12-21T17:00:00-05:00", "2026-12-22T09:00:00-05:00")
	check(t, week, "2026-12-25T18:00:00-05:00", "2026-12-28T09:00:00-05:00") // viernes: hasta el lunes
	check(t, week, "2026-12-21T14:00:00Z", "")                               // la misma hora dicha en UTC

	night := parse(t, "Etc/UTC", "22:00", "06:00", time.Friday)
	check(t, night, "2026-12-25T23:00:00Z", "")
	check(t, night, "2026-12-26T05:59:00Z", "") // el sábado sigue siendo la noche del viernes
	check(t, night, "2026-12-26T06:00:00Z", "2027-01-01T22:00:00Z")
	check(t, night, "2026-12-25T05:00:00Z", "2026-12-25T22:00:00Z") // la madrugada del viernes es del jueves, sin marcar

	whole := parse(t, "Etc/UTC", "00:00", "00:00", time.Sunday)
	check(t, whole, "2026-12-27T23:59:00Z", "")
	check(t, whole, "2026-12-28T00:00:00Z", "2027-01-03T00:00:00Z")
}

func TestDaylightSaving(t *testing.T) {
	// Europe/Madrid: el 28 de marzo de 2027 las 02:00 pasan a ser las 03:00; el 31 de octubre las 03:00 vuelven a las 02:00.
	morning := parse(t, "Europe/Madrid", "09:00", "17:00", time.Saturday, time.Sunday)
	check(t, morning, "2027-03-27T18:00:00+01:00", "2027-03-28T09:00:00+02:00") // la hora de reloj no se mueve

	gap := parse(t, "Europe/Madrid", "02:30", "04:00", time.Sunday)
	check(t, gap, "2027-03-28T01:00:00+01:00", "2027-03-28T03:00:00+02:00") // 02:30 no existe ese día

	lost := parse(t, "Europe/Madrid", "02:15", "02:45", time.Sunday)
	check(t, lost, "2027-03-21T03:00:00+01:00", "2027-04-04T02:15:00+02:00") // el domingo del salto se queda sin franja

	twice := parse(t, "Europe/Madrid", "02:00", "02:30", time.Sunday)
	check(t, twice, "2027-10-31T02:10:00+02:00", "")
	check(t, twice, "2027-10-31T02:40:00+02:00", "2027-10-31T02:00:00+01:00") // la hora repetida vuelve a abrir
	check(t, twice, "2027-10-31T02:10:00+01:00", "")
}

func TestParseRejects(t *testing.T) {
	day := []time.Weekday{time.Monday}
	for _, c := range []struct {
		zone     string
		days     []time.Weekday
		from, to string
		want     error
	}{
		{"", day, "09:00", "17:00", horario.ErrZone},
		{"Local", day, "09:00", "17:00", horario.ErrZone},
		{"Marte/Olimpo", day, "09:00", "17:00", horario.ErrZone},
		{"Etc/UTC", nil, "09:00", "17:00", horario.ErrDays},
		{"Etc/UTC", day, "9 am", "17:00", horario.ErrTime},
		{"Etc/UTC", day, "09:00", "24:00", horario.ErrTime},
	} {
		if _, err := horario.Parse(c.zone, c.days, c.from, c.to); err != c.want {
			t.Errorf("%q %v %s-%s: %v", c.zone, c.days, c.from, c.to, err)
		}
	}
}
