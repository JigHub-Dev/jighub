package webhooks_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// El parte diario está apagado hasta que lo enciende una persona que puede cambiar el webhook (un agente no); sale una vez al
// día, solo si pasó algo, con cifras y enlaces, y se apaga cuando esa persona deja de poder o su cuenta se suspende.
func TestParteDiarioAlChat(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	person := func(handle, role string) store.User {
		t.Helper()
		u, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: e.org.ID, UserID: u.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.p.ID, UserID: &u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	ana, bea := person("ana", "maintainer"), person("bea", "contributor")
	// Un agente con el rol que a una persona le bastaría.
	bot, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "obrero", DisplayName: "Obrero", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: e.org.ID, UserID: bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.p.ID, UserID: &bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	create := func(sc webhooks.Scope, format string) webhooks.Hook {
		t.Helper()
		h, _, err := e.s.Create(e.ctx, sc, &ana.ID, webhooks.Input{Name: format, URL: r.srv.URL, Format: format, Events: []string{webhooks.LandCreated}})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	mine := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	chat := create(mine, "slack")
	if chat.Daily != nil {
		t.Fatal("el parte empieza apagado")
	}
	for _, c := range []struct {
		hook webhooks.Hook
		by   store.User
		d    webhooks.Daily
		want error
	}{
		{create(mine, "json"), ana, webhooks.Daily{Hour: 9}, webhooks.ErrDailyScope},
		{create(webhooks.Scope{OrgID: e.org.ID}, "slack"), ana, webhooks.Daily{Hour: 9}, webhooks.ErrDailyScope},
		{chat, ana, webhooks.Daily{Hour: 24}, webhooks.ErrDailyHour},
		{chat, ana, webhooks.Daily{Hour: 9, Zone: "Marte/Olimpo"}, webhooks.ErrDailyZone},
		{chat, bea, webhooks.Daily{Hour: 9}, webhooks.ErrDailyDenied},
		{chat, bot, webhooks.Daily{Hour: 9}, webhooks.ErrDailyDenied},
	} {
		if _, err := e.s.SetDaily(e.ctx, c.hook.ID, c.by.ID, &c.d); !errors.Is(err, c.want) {
			t.Errorf("%s %+v: %v, quería %v", c.hook.Format, c.d, err, c.want)
		}
	}
	h, err := e.s.SetDaily(e.ctx, chat.ID, ana.ID, &webhooks.Daily{Hour: 9})
	if err != nil || h.Daily == nil || h.Daily.Hour != 9 || h.Daily.Zone != "UTC" {
		t.Fatalf("encender: %+v %v", h.Daily, err)
	}
	figures := webhooks.DailyFigures{Landed: 3, Reverted: 1, Red: 1, Stuck: 2, Waiting: 4, Happened: true}
	e.s.Counts = func(context.Context, authz.Actor, store.Project, time.Time, time.Time) (webhooks.DailyFigures, error) {
		return figures, nil
	}
	day := time.Now().UTC().Truncate(24 * time.Hour)
	send := func(days, hour, want int) {
		t.Helper()
		at := day.AddDate(0, 0, days).Add(time.Duration(hour)*time.Hour + 5*time.Minute)
		if n, err := e.s.SendDaily(e.ctx, at); err != nil || n != want {
			t.Fatalf("día %d a las %d: %d %v, quería %d", days, hour, n, err, want)
		}
	}
	send(1, 8, 0)
	send(1, 9, 1)
	send(1, 9, 0) // repetir el trabajo no repite el parte
	send(1, 23, 0)
	if r.count() != 1 {
		t.Fatalf("entregas: %d", r.count())
	}
	body := string(r.hits[0].body)
	for _, want := range []string{"Parte diario de acme/abierto", "Entrados: 3", "Revertidos: 1", "Tronco en rojo: 1", "Atascos: 2", "Esperan a una persona: 4",
		"https://hub.example.com/acme/abierto/enjambre"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q en %s", want, body)
		}
	}
	figures.Happened = false
	send(2, 9, 0) // no pasó nada
	figures.Happened = true
	send(2, 10, 0) // ese día ya se miró
	if _, err := e.pool.Exec(e.ctx, `DELETE FROM project_roles WHERE user_id = $1`, ana.ID); err != nil {
		t.Fatal(err)
	}
	send(3, 9, 0)
	if h, err = e.s.Get(e.ctx, chat.ID); err != nil || h.Daily != nil || r.count() != 1 {
		t.Fatalf("sin permiso se apaga: %+v %d %v", h.Daily, r.count(), err)
	}
	on := func() {
		t.Helper()
		if _, err := e.s.SetDaily(e.ctx, chat.ID, ana.ID, &webhooks.Daily{Hour: 9}); err != nil {
			t.Fatal(err)
		}
	}
	off := func(why string) {
		t.Helper()
		if h, err := e.s.Get(e.ctx, chat.ID); err != nil || h.Daily != nil || r.count() != 1 {
			t.Fatalf("%s: %+v %d %v", why, h.Daily, r.count(), err)
		}
	}
	if err := e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.p.ID, UserID: &ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	// Un agente que manda el webhook a otro sitio se queda sin el parte.
	on()
	asBot := authz.WithActor(e.ctx, func() authz.Actor { return authz.ActorOf(bot) })
	if _, err := e.s.Update(asBot, chat.ID, webhooks.Input{Name: "slack", URL: r.srv.URL + "/otro", Format: "slack", Events: []string{webhooks.LandCreated}}); err != nil {
		t.Fatal(err)
	}
	off("redirigido por un agente")
	// Uno que quedara a nombre de un agente se apaga sin salir.
	on()
	if _, err := e.pool.Exec(e.ctx, `UPDATE webhooks SET daily_by = $1, daily_day = '' WHERE id = $2`, bot.ID, chat.ID); err != nil {
		t.Fatal(err)
	}
	send(4, 9, 0)
	off("a nombre de un agente")
	on()
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET disabled_at = now() WHERE id = $1`, ana.ID); err != nil {
		t.Fatal(err)
	}
	send(5, 9, 0)
	off("cuenta suspendida")
}

// flakyRoles falla una sola lectura de permisos: la que hace «left».
type flakyRoles struct {
	store.Querier
	left *int
}

func (f flakyRoles) fail() error {
	if *f.left--; *f.left == 0 {
		return errors.New("base caída")
	}
	return nil
}

func (f flakyRoles) GetUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	if err := f.fail(); err != nil {
		return store.User{}, err
	}
	return f.Querier.GetUser(ctx, id)
}

func (f flakyRoles) GetProjectByID(ctx context.Context, id uuid.UUID) (store.Project, error) {
	if err := f.fail(); err != nil {
		return store.Project{}, err
	}
	return f.Querier.GetProjectByID(ctx, id)
}

func (f flakyRoles) GetOrgMemberRole(ctx context.Context, arg store.GetOrgMemberRoleParams) (string, error) {
	if err := f.fail(); err != nil {
		return "", err
	}
	return f.Querier.GetOrgMemberRole(ctx, arg)
}

func (f flakyRoles) RolesOfUserOnProject(ctx context.Context, arg store.RolesOfUserOnProjectParams) ([]string, error) {
	if err := f.fail(); err != nil {
		return nil, err
	}
	return f.Querier.RolesOfUserOnProject(ctx, arg)
}

// No poder comprobar el permiso de quien encendió el parte no lo apaga, falle la lectura que falle: se reintenta.
func TestParteDiarioNoSeApagaPorUnFallo(t *testing.T) {
	e := setup(t)
	ana, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: e.org.ID, UserID: ana.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.p.ID, UserID: &ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	h, _, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}, &ana.ID,
		webhooks.Input{Name: "chat", URL: "http://127.0.0.1:1", Format: "slack", Events: []string{webhooks.LandCreated}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.SetDaily(e.ctx, h.ID, ana.ID, &webhooks.Daily{Hour: 9}); err != nil {
		t.Fatal(err)
	}
	early := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 1).Add(8 * time.Hour) // antes de su hora: solo mira el permiso
	for n := 1; ; n++ {
		left := n
		s := webhooks.New(flakyRoles{e.q, &left}, webhooks.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com"})
		s.Counts = func(context.Context, authz.Actor, store.Project, time.Time, time.Time) (webhooks.DailyFigures, error) {
			return webhooks.DailyFigures{}, nil
		}
		if _, err := s.SendDaily(e.ctx, early); err != nil {
			t.Fatal(err)
		}
		if got, err := e.s.Get(e.ctx, h.ID); err != nil || got.Daily == nil {
			t.Fatalf("con la lectura %d caída se apagó: %v", n, err)
		}
		if left > 0 { // ya no quedan lecturas que hacer fallar
			return
		}
	}
}
