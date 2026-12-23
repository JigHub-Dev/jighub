package listo

import (
	"slices"
	"testing"
	"time"

	"jighub/internal/horario"
	"jighub/internal/issues"
	"jighub/internal/store"
)

func kinds(items []Item) []string {
	var out []string
	for _, i := range items {
		out = append(out, i.Kind+":"+string(i.Level))
	}
	return out
}

func TestQueueItems(t *testing.T) {
	for name, c := range map[string]struct {
		list []issues.QueueItem
		want []string
	}{
		"vacía":       {nil, []string{"queue_empty:para"}},
		"hay trabajo": {[]issues.QueueItem{{Number: 1, MaxTries: 3}}, nil},
		"solo lo tomado": {[]issues.QueueItem{{Number: 1, Holder: "uno", MaxTries: 3}},
			[]string{"queue_nothing_left:ojo"}},
		"nada que tomar": {[]issues.QueueItem{{Number: 1, Unmatched: "nadie", MaxTries: 3}, {Number: 2, Tries: 3, MaxTries: 3}},
			[]string{"queue_nothing:para", "queue_unmatched:ojo", "queue_exhausted:ojo"}},
		"una bloqueada y otra libre": {[]issues.QueueItem{{Number: 1, Blocked: true, MaxTries: 3}, {Number: 2, MaxTries: 3}},
			[]string{"queue_blocked:ojo"}},
	} {
		if got := kinds(queueItems(c.list)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, quería %v", name, got, c.want)
		}
	}
}

func TestTokenItems(t *testing.T) {
	now := time.Now()
	until, short, long := now.Add(10*time.Hour), now.Add(time.Hour), now.Add(48*time.Hour)
	var none time.Time
	for name, c := range map[string]struct {
		take, land time.Time
		want       []string
	}{
		"sin token":             {none, none, []string{"agent_no_token:para"}},
		"vence antes":           {short, short, []string{"agent_token_expires:para"}},
		"no entra cambios":      {long, none, []string{"agent_cannot_land:ojo"}},
		"deja de entrar":        {long, short, []string{"agent_token_expires:para"}},
		"no toma toda la noche": {short, long, []string{"agent_cannot_take:ojo"}},
		"llega a la mañana":     {long, long, nil},
	} {
		if got := kinds(tokenItems("bot", c.take, c.land, until)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, quería %v", name, got, c.want)
		}
	}
}

func TestHoursItem(t *testing.T) {
	// Un lunes a las 22:00 UTC, con la noche hasta las 08:00.
	now := time.Date(2027, 1, 4, 22, 0, 0, 0, time.UTC)
	until := now.Add(10 * time.Hour)
	const all = 0x7f
	for name, c := range map[string]struct {
		from, to int
		want     []string
	}{
		"todo el día":       {0, 0, nil},
		"cubre la noche":    {20 * 60, 9 * 60, nil},
		"solo de día":       {9 * 60, 17 * 60, []string{"agent_hours:para"}},
		"deja de poder":     {20 * 60, 2 * 60, []string{"agent_hours:ojo"}},
		"empieza más tarde": {2 * 60, 12 * 60, []string{"agent_hours:ojo"}},
	} {
		i, bad, err := hoursItem("bot", horario.Schedule{Zone: "UTC", Days: all, From: c.from, To: c.to}, now, until)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		if bad {
			got = kinds([]Item{i})
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v %q, quería %v", name, got, i.Title, c.want)
		}
	}
}

func TestMachineItemAndSummary(t *testing.T) {
	if i, bad := machineItem(0, 1, 2); !bad || i.Level != Stops {
		t.Errorf("con ejecuciones esperando: %v %v", i, bad)
	}
	if i, bad := machineItem(0, 1, 0); !bad || i.Level != Watch {
		t.Errorf("sin señal: %v %v", i, bad)
	}
	if _, bad := machineItem(1, 1, 2); bad {
		t.Error("con una máquina encendida no hay nada que decir")
	}
	if r := (Report{}); !r.Ready() || r.Summary() != "Todo listo para esta noche." {
		t.Errorf("vacío: %q", r.Summary())
	}
	if r := (Report{Missing: []string{"jig"}}); r.Ready() {
		t.Error("sin haber podido mirar no está listo")
	}
	for v, want := range map[string]int{"": DefaultHours, "24": 24} {
		if n, err := ParseHours(v); err != nil || n != want {
			t.Errorf("%q: %d %v", v, n, err)
		}
	}
	for _, v := range []string{"0", "49", "x"} {
		if _, err := ParseHours(v); err == nil {
			t.Errorf("%q vale", v)
		}
	}
}

// El teléfono solo cuenta como aviso si no calla: el silencio de la noche es el rato en que callan todos a la vez.
func TestSilencioDelTelefono(t *testing.T) {
	now := time.Date(2027, 1, 4, 21, 0, 0, 0, time.UTC)
	until := now.Add(10 * time.Hour)
	phone := func(from, to int16) store.PushDevice {
		return store.PushDevice{Tz: "UTC", QuietFrom: &from, QuietTo: &to}
	}
	night, day, late := phone(23*60, 7*60), phone(9*60, 17*60), phone(2*60, 5*60)
	at := func(day, hour int) time.Time { return time.Date(2027, 1, day, hour, 0, 0, 0, time.UTC) }
	for name, c := range map[string]struct {
		devices  []store.PushDevice
		from, to time.Time
	}{
		"sin teléfono":          {nil, time.Time{}, time.Time{}},
		"sin horas de silencio": {[]store.PushDevice{{Tz: "UTC"}}, time.Time{}, time.Time{}},
		"calla de día":          {[]store.PushDevice{day}, time.Time{}, time.Time{}},
		"calla de noche":        {[]store.PushDevice{night}, at(4, 23), at(5, 7)},
		"otro suena":            {[]store.PushDevice{night, day}, time.Time{}, time.Time{}},
		"callan a la vez":       {[]store.PushDevice{night, late}, at(5, 2), at(5, 5)},
	} {
		if from, to := silence(c.devices, now, until); !from.Equal(c.from) || !to.Equal(c.to) {
			t.Errorf("%s: %v a %v, quería %v a %v", name, from, to, c.from, c.to)
		}
	}
	if i := quietItem(at(4, 23), at(5, 7), now, true); i.Kind != "notice_quiet" || i.Level != Watch {
		t.Errorf("aviso: %+v", i)
	}
}
