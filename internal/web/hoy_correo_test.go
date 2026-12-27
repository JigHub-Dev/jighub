package web_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// El correo sale a la hora de cada persona en su zona, una vez al día, solo si pasó algo y solo de los proyectos que eligió,
// con el texto ajeno sin enlaces; si la quitan de un proyecto antes de enviar, no sale nada de él.
func TestHoyCorreoASuHoraYConSusPermisos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.srv.SetMail(true)
	e.srv.SetUnsubscribe([]byte("clave de prueba"))
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	address := "eva@ejemplo.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: eva.ID, Email: &address}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: eva.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	var projects []store.Project
	for _, slug := range []string{"elegido", "otro"} {
		p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &eva.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		projects = append(projects, p)
	}
	if _, err := notify.SetDayFrequency(ctx, e.q, eva.ID, notify.EveryDay); err != nil {
		t.Fatal(err)
	}
	if err := notify.SetDaySchedule(ctx, e.q, eva.ID, notify.DaySchedule{Hour: 8, Zone: "America/Bogota", Projects: []uuid.UUID{projects[0].ID}}); err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation("America/Bogota")
	if err != nil {
		t.Fatal(err)
	}
	y, m, d := time.Now().In(zone).Date()
	at := func(days, hour, minute int) time.Time { return time.Date(y, m, d+days, hour, minute, 59, 0, zone) }
	run := func(when time.Time, want int) {
		t.Helper()
		if n, err := e.srv.DayDigestsForTest(ctx, when); err != nil || n != want {
			t.Fatalf("%s: %d %v, quería %d", when, n, err, want)
		}
	}
	mail := func() (got string) {
		t.Helper()
		for _, x := range flushMail(t, e) {
			if x.to == address {
				got += x.body
			}
		}
		return got
	}

	run(at(-1, 23, 59), 0) // no pasó nada
	for i, p := range projects {
		landAt(t, e, p, int64(11+i), "bot", "", "ver http://malo.test/x", 0)
	}
	run(at(0, 7, 0), 0) // todavía no es su hora
	run(at(0, 23, 59), 1)
	run(at(0, 23, 59), 0) // una vez al día
	got := mail()
	for _, want := range []string{"Lo último que entró:", "equipo/elegido @11 (bot)", "http[://]malo.test", notify.UnsubscribePath + "?t="} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q: %s", want, got)
		}
	}
	for _, never := range []string{"equipo/otro", "http://malo.test"} {
		if strings.Contains(got, never) {
			t.Errorf("sobra %q: %s", never, got)
		}
	}

	// Al día siguiente vuelve a haber algo, pero la quitan del proyecto entre preparar y enviar: no sale.
	landAt(t, e, projects[0], 13, "bot", "", "después", -24*time.Hour) // cae dentro del día siguiente, a la hora que sea
	run(at(1, 23, 59), 1)
	e.sql(t, `DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2`, projects[0].ID, eva.ID)
	if got := mail(); got != "" {
		t.Errorf("tras quitarla del proyecto: %s", got)
	}
}

// El formulario de los ajustes de avisos guarda la hora, la zona y los proyectos, y no guarda lo que no vale.
func TestHoyCorreoFormulario(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	e.srv.SetMail(true)
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	expect(t, e.get(t, "/ajustes/avisos"), 200, `name="hora"`, `name="zona"`, `name="proyecto"`)
	save := func(form url.Values) notify.DaySchedule {
		t.Helper()
		expect(t, e.cpost(t, "/ajustes/avisos/resumen", form), http.StatusSeeOther)
		_, sched, err := notify.DaySettings(ctx, e.q, ana.ID)
		if err != nil {
			t.Fatal(err)
		}
		return sched
	}
	got := save(url.Values{"frecuencia": {"dia"}, "hora": {"7"}, "zona": {"America/Bogota"}, "con_proyectos": {"1"}, "proyecto": {p.ID.String()}})
	if got.Hour != 7 || got.Zone != "America/Bogota" || !slices.Equal(got.Projects, []uuid.UUID{p.ID}) {
		t.Fatalf("guardado: %+v", got)
	}
	for _, bad := range []url.Values{
		{"frecuencia": {"dia"}, "zona": {"Marte/Olimpo"}},
		{"frecuencia": {"dia"}, "hora": {"25"}},
		{"frecuencia": {"dia"}, "con_proyectos": {"1"}, "proyecto": {uuid.NewString()}},
	} {
		if after := save(bad); after.Hour != 7 || after.Zone != "America/Bogota" || len(after.Projects) != 1 {
			t.Errorf("%v: %+v", bad, after)
		}
	}
	if after := save(url.Values{"frecuencia": {"dia"}, "con_proyectos": {"1"}}); len(after.Projects) != 0 {
		t.Errorf("sin marcar ninguno son todos: %+v", after)
	}
}
