package automations_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/issues"
	"jighub/internal/store"
)

var weekly = automations.RecurringInput{Title: "revisar dependencias", Body: "lista", Every: "week", Weekdays: []int{1}, Hour: 9}

func (e env) recur(t *testing.T, actor authz.Actor, in automations.RecurringInput) automations.Recurring {
	t.Helper()
	r, err := e.svc.CreateRecurring(context.Background(), actor, e.cp, in)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// due deja la fecha cumplida, como si hubiera llegado.
func (e env) due(t *testing.T) {
	t.Helper()
	e.exec(t, `UPDATE recurring_issues SET next_at = now() - interval '1 minute'`)
}

func (e env) tick(t *testing.T) int {
	t.Helper()
	e.exec(t, `UPDATE recurring_issues SET checked_at = NULL`)
	n, err := e.svc.RunDue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (e env) issues(t *testing.T) int {
	t.Helper()
	return e.count(t, `SELECT count(*) FROM issues WHERE project_id = $1`, e.p.ID)
}

func (e env) offFor(t *testing.T, reason string) {
	t.Helper()
	if n := e.count(t, `SELECT count(*) FROM recurring_issues WHERE NOT enabled AND disabled_reason = $1`, reason); n != 1 {
		t.Fatalf("no se apagó por %q", reason)
	}
}

func TestFechasSiguientes(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		every              string
		weekday, day, hour int
		after, want        string
	}{
		{"week", 1, 0, 9, "2026-12-21 08:59", "2026-12-21 09:00"}, // lunes, antes de la hora
		{"week", 1, 0, 9, "2026-12-21 09:00", "2026-12-28 09:00"}, // justo la hora: la siguiente
		{"week", 0, 0, 0, "2026-12-22 12:00", "2026-12-27 00:00"},
		{"day", 0, 0, 3, "2026-12-31 02:59", "2026-12-31 03:00"},
		{"day", 0, 0, 3, "2026-12-31 03:00", "2027-01-01 03:00"},
		{"month", 0, 31, 7, "2027-01-31 07:00", "2027-02-28 07:00"},
		{"month", 0, 31, 7, "2027-02-28 07:00", "2027-03-31 07:00"},
		{"month", 0, 30, 7, "2028-02-01 00:00", "2028-02-29 07:00"},
		{"month", 0, 15, 7, "2026-12-20 00:00", "2027-01-15 07:00"},
	} {
		if got := automations.NextDate(c.every, []int{c.weekday}, 1, c.day, c.hour, time.Time{}, at(c.after)); !got.Equal(at(c.want)) {
			t.Errorf("%s %d/%d %d tras %s: %s, se esperaba %s", c.every, c.weekday, c.day, c.hour, c.after, got, c.want)
		}
	}
}

// Varios días y cada dos semanas: las semanas que tocan las marca la fecha anterior.
func TestFechasConVariosDiasYCadaDosSemanas(t *testing.T) {
	at := func(s string) time.Time {
		if s == "" {
			return time.Time{}
		}
		v, err := time.Parse("2006-01-02 15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		weeks             int
		prev, after, want string
	}{
		{1, "", "2026-12-21 09:00", "2026-12-24 09:00"}, // del lunes al jueves
		{1, "", "2026-12-24 09:00", "2026-12-28 09:00"},
		{2, "", "2026-12-25 12:00", "2026-12-28 09:00"}, // sin anterior, la primera que llegue
		{2, "2026-12-21 09:00", "2026-12-21 09:00", "2026-12-24 09:00"},
		{2, "2026-12-24 09:00", "2026-12-24 09:00", "2027-01-04 09:00"},
		{2, "2026-12-24 09:00", "2027-02-02 00:00", "2027-02-04 09:00"}, // tras un parón, sigue en sus semanas
	} {
		if got := automations.NextDate("week", []int{1, 4}, c.weeks, 0, 9, at(c.prev), at(c.after)); !got.Equal(at(c.want)) {
			t.Errorf("cada %d tras %s (anterior %q): %s, se esperaba %s", c.weeks, c.after, c.prev, got, c.want)
		}
	}
}

func TestEditarUnRepetidoSinBorrarlo(t *testing.T) {
	e := setup(t)
	r := e.recur(t, authz.ActorOf(e.ana), weekly)
	ctx := context.Background()
	got, err := e.svc.EditRecurring(ctx, authz.ActorOf(e.ana), e.cp, r.ID, func(in *automations.RecurringInput) {
		in.Title, in.Weekdays, in.EveryWeeks = "otra cosa", []int{4, 1, 4}, 2
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != r.ID || got.Title != "otra cosa" || got.Body != r.Body || got.Schedule() != "cada dos semanas, lunes y jueves a las 09:00 UTC" {
		t.Fatalf("editada: %q %q %q", got.Title, got.Body, got.Schedule())
	}
	// Sin tocar el horario, la próxima fecha no se mueve.
	same, err := e.svc.EditRecurring(ctx, authz.ActorOf(e.ana), e.cp, r.ID, func(in *automations.RecurringInput) { in.Body = "la lista nueva" })
	if err != nil {
		t.Fatal(err)
	}
	if !same.NextAt.Equal(got.NextAt) || same.Body != "la lista nueva" {
		t.Fatalf("próxima %s, antes %s", same.NextAt, got.NextAt)
	}
}

func TestRepetidoCreaUnoSinRafagaYConSuAutora(t *testing.T) {
	e := setup(t)
	in := weekly
	in.Labels, in.Assignees = []string{"fallo"}, []string{"@ana"}
	r := e.recur(t, authz.ActorOf(e.ana), in)
	if got := e.tick(t); got != 0 || e.issues(t) != 0 {
		t.Fatalf("antes de la fecha: %d", got)
	}
	// Cuarenta días sin pasar: se saltaron varios lunes y se crea uno solo.
	later := time.Now().AddDate(0, 0, 40)
	e.svc.Now = func() time.Time { return later }
	if got := e.tick(t); got != 1 || e.issues(t) != 1 {
		t.Fatalf("atrasados: %d, issues %d", got, e.issues(t))
	}
	if got := e.tick(t); got != 0 || e.issues(t) != 1 {
		t.Fatalf("segunda pasada: %d", got)
	}
	list, err := e.svc.ListRecurring(context.Background(), authz.ActorOf(e.ana), e.cp)
	if err != nil || len(list) != 1 {
		t.Fatalf("lista: %v %v", list, err)
	}
	got := list[0]
	if got.ID != r.ID || got.LastNumber == 0 || got.LastAt == nil || !got.NextAt.After(later) || got.NextAt.Sub(later) > 7*24*time.Hour {
		t.Fatalf("fechas: %+v", got)
	}
	i, err := e.iss.Load(context.Background(), e.cp, got.LastNumber)
	if err != nil {
		t.Fatal(err)
	}
	if i.Title != in.Title || i.AuthorID == nil || *i.AuthorID != e.ana.ID || len(i.Labels) != 1 || len(i.Assignees) != 1 {
		t.Fatalf("issue: %+v", i)
	}
}

func TestRepetidoNoDuplicaMientrasElAnteriorSigaAbierto(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := authz.ActorOf(e.ana)
	r := e.recur(t, ana, weekly)
	if !r.SkipIfOpen {
		t.Fatal("una nueva nace sin duplicar")
	}
	e.due(t)
	if got := e.tick(t); got != 1 {
		t.Fatalf("primera: %d", got)
	}
	e.due(t)
	if got := e.tick(t); got != 0 || e.issues(t) != 1 {
		t.Fatalf("duplicó: %d", got)
	}
	load := func() automations.Recurring {
		list, err := e.svc.ListRecurring(ctx, ana, e.cp)
		if err != nil || len(list) != 1 {
			t.Fatalf("lista: %v %v", list, err)
		}
		return list[0]
	}
	got := load()
	if got.SkippedAt == nil || got.SkippedNumber != got.LastNumber || !got.NextAt.After(time.Now()) || got.SkipNote() == "" {
		t.Fatalf("salto sin anotar: %+v", got)
	}
	// Cerrado el anterior, la siguiente fecha abre otro y la nota se va.
	e.exec(t, `UPDATE issues SET state = 'closed', close_reason = 'resolved' WHERE project_id = $1`, e.p.ID)
	e.due(t)
	if n := e.tick(t); n != 1 || e.issues(t) != 2 {
		t.Fatalf("cerrado el anterior: %d", n)
	}
	if got := load(); got.SkippedAt != nil || got.SkipNote() != "" {
		t.Fatalf("la nota sigue: %+v", got)
	}
	// Sin la opción (como las que ya existían) abre uno en cada fecha.
	if changed, err := e.svc.SetRecurringSkipIfOpen(ctx, ana, e.cp, r.ID, false); err != nil || !changed {
		t.Fatalf("quitar: %v %v", changed, err)
	}
	e.due(t)
	if n := e.tick(t); n != 1 || e.issues(t) != 3 {
		t.Fatalf("sin la opción: %d", n)
	}
	if _, err := e.svc.SetRecurringSkipIfOpen(ctx, authz.ActorOf(e.beto), e.cp, r.ID, true); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("sin rol: %v", err)
	}
}

func TestRepetidoDosPasadasALaVezCreanUno(t *testing.T) {
	e := setup(t)
	always := false
	in := weekly
	in.SkipIfOpen = &always
	e.recur(t, authz.ActorOf(e.ana), in)
	for range 5 {
		before := e.issues(t)
		e.due(t)
		e.exec(t, `UPDATE recurring_issues SET checked_at = NULL`)
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := e.svc.RunDue(context.Background()); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		if got := e.issues(t) - before; got != 1 {
			t.Fatalf("issues de una fecha: %d", got)
		}
	}
}

func TestRepetidoSoloQuienMantieneYSeApagaSinPermiso(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.svc.CreateRecurring(ctx, authz.ActorOf(e.beto), e.cp, weekly); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("sin rol: %v", err)
	}
	r := e.recur(t, authz.ActorOf(e.ana), weekly)
	if _, err := e.svc.ListRecurring(ctx, authz.ActorOf(e.beto), e.cp); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("lista sin rol: %v", err)
	}
	if err := e.svc.DeleteRecurring(ctx, authz.ActorOf(e.beto), e.cp, r.ID); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("borrar sin rol: %v", err)
	}
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.ana.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	// Se apaga aunque todavía no le toque.
	if got := e.tick(t); got != 0 || e.issues(t) != 0 {
		t.Fatalf("actuó: %d", got)
	}
	e.offFor(t, automations.ReasonOwner)
	if k := e.count(t, `SELECT count(*) FROM audit_events WHERE action = 'automation.disabled' AND resource_kind = 'recurring_issue'`); k != 1 {
		t.Fatalf("auditoría: %d", k)
	}
}

func TestRepetidoConToken(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	_, narrow := e.pat(t, e.ana, "sin-comentar", nil, authz.ProjectRead, authz.ProjectSettings)
	if _, err := e.svc.CreateRecurring(ctx, narrow, e.cp, weekly); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("token estrecho: %v", err)
	}
	id, actor := e.pat(t, e.ana, "ci", nil, authz.ProjectRead, authz.ProjectSettings, authz.ProjectComment)
	labeled := weekly
	labeled.Labels = []string{"fallo"} // poner etiquetas pide project.land
	if _, err := e.svc.CreateRecurring(ctx, actor, e.cp, labeled); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("etiquetas sin land: %v", err)
	}
	if !e.recur(t, actor, weekly).TokenLimited() {
		t.Fatal("sin límite")
	}
	e.due(t)
	if got := e.tick(t); got != 1 {
		t.Fatalf("no creó: %d", got)
	}
	e.exec(t, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1`, id)
	e.due(t)
	if got := e.tick(t); got != 0 || e.issues(t) != 1 {
		t.Fatalf("creó con el token revocado: %d", got)
	}
	e.offFor(t, automations.ReasonToken)
}

func TestRepetidoNoActuaArchivadoNiSinIssuesYTraspasarLoBorra(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.recur(t, authz.ActorOf(e.ana), weekly)
	e.due(t)
	for _, c := range []struct{ off, on string }{
		{`UPDATE projects SET archived_at = now()`, `UPDATE projects SET archived_at = NULL`},
		{`UPDATE projects SET issues_off = true`, `UPDATE projects SET issues_off = false`},
	} {
		e.exec(t, c.off)
		if got := e.tick(t); got != 0 || e.issues(t) != 0 {
			t.Fatalf("%s: %d", c.off, got)
		}
		e.exec(t, c.on)
	}
	if got := e.tick(t); got != 1 {
		t.Fatalf("al volver: %d", got)
	}
	other, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE projects SET org_id = $1 WHERE id = $2`, other.ID, e.p.ID)
	if n := e.count(t, `SELECT count(*) FROM recurring_issues`); n != 0 {
		t.Fatalf("siguen tras el traspaso: %d", n)
	}
}

func TestRepetidoDesdePlantilla(t *testing.T) {
	e := setup(t)
	catalog := issues.Catalog{BlankEnabled: false, Templates: []issues.Template{{Slug: "cierre", Name: "Cierre", Kind: "issue", Form: true,
		Labels: []string{"fallo"}, Fields: []issues.Field{{Type: issues.FieldCheckboxes, ID: "pasos", Label: "Pasos", Options: []string{"uno", "dos"}}}}}}
	e.svc.Catalog = func(context.Context, store.Project) (issues.Catalog, error) { return catalog, nil }
	ctx := context.Background()
	if _, err := e.svc.CreateRecurring(ctx, authz.ActorOf(e.ana), e.cp, weekly); !errors.Is(err, automations.ErrTemplateRequired) {
		t.Fatalf("en blanco: %v", err)
	}
	in := automations.RecurringInput{Title: "cierre de mes", Template: "cierre", Every: "month", Day: 31, Hour: 8}
	r := e.recur(t, authz.ActorOf(e.ana), in)
	e.due(t)
	if got := e.tick(t); got != 1 {
		t.Fatalf("no creó: %d", got)
	}
	if n := e.count(t, `SELECT count(*) FROM conv_comments WHERE project_id = $1 AND role = 'description' AND body LIKE '%- [ ] uno%- [ ] dos%'`, e.p.ID); n != 1 {
		t.Fatalf("sin las casillas de la plantilla")
	}
	list, err := e.svc.ListRecurring(ctx, authz.ActorOf(e.ana), e.cp)
	if err != nil || list[0].ID != r.ID || !strings.Contains(list[0].Schedule(), "el día 31") {
		t.Fatalf("lista: %v %v", list, err)
	}
	catalog.Templates = nil
	e.due(t)
	if got := e.tick(t); got != 0 {
		t.Fatalf("creó sin plantilla: %d", got)
	}
	e.offFor(t, automations.ReasonTemplate)
}

func TestRepetidoTopePausaYBorrado(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := authz.ActorOf(e.ana)
	first := e.recur(t, ana, weekly)
	for range automations.MaxRecurring - 1 {
		e.recur(t, ana, weekly)
	}
	if _, err := e.svc.CreateRecurring(ctx, ana, e.cp, weekly); !errors.Is(err, automations.ErrTooManyRecurring) {
		t.Fatalf("tope: %v", err)
	}
	if changed, err := e.svc.SetRecurringEnabled(ctx, ana, e.cp, first.ID, false); err != nil || !changed {
		t.Fatalf("pausar: %v %v", changed, err)
	}
	e.due(t)
	e.exec(t, `UPDATE recurring_issues SET enabled = false WHERE id <> $1`, first.ID)
	if got := e.tick(t); got != 0 {
		t.Fatalf("pausada creó: %d", got)
	}
	// Encenderla no recupera la fecha saltada.
	if _, err := e.svc.SetRecurringEnabled(ctx, ana, e.cp, first.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := e.tick(t); got != 0 || e.issues(t) != 0 {
		t.Fatalf("recuperó: %d", got)
	}
	if err := e.svc.DeleteRecurring(ctx, ana, e.cp, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeleteRecurring(ctx, ana, e.cp, first.ID); !errors.Is(err, automations.ErrRecurringNotFound) {
		t.Fatalf("borrar dos veces: %v", err)
	}
}

// Quien la puso pierde el acceso, o su cuenta queda desactivada o suspendida: no se abre nada más a su nombre y quien mantiene
// el proyecto recibe un aviso, uno solo y sin nada de la cuenta.
func TestRepetidoAvisaAQuienMantieneAlApagarse(t *testing.T) {
	for name, lose := range map[string]func(t *testing.T, e env){
		"pierde el acceso": func(t *testing.T, e env) {
			if err := e.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.ana.ID, Role: "reader"}); err != nil {
				t.Fatal(err)
			}
		},
		// Suspender desactiva la cuenta y revoca sus tokens: el motivo sigue siendo la cuenta, y se avisa.
		"cuenta suspendida": func(t *testing.T, e env) {
			e.exec(t, `UPDATE users SET disabled_at = now() WHERE id = $1`, e.ana.ID)
			e.exec(t, `UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1`, e.ana.ID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			carla, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: carla.ID, Role: "maintainer"}); err != nil {
				t.Fatal(err)
			}
			_, actor := e.pat(t, e.ana, "ci", nil, authz.ProjectRead, authz.ProjectSettings, authz.ProjectComment)
			e.recur(t, actor, weekly)
			lose(t, e)
			e.due(t)
			for range 2 {
				if got := e.tick(t); got != 0 || e.issues(t) != 0 {
					t.Fatalf("abrió a su nombre: %d", got)
				}
			}
			e.offFor(t, automations.ReasonOwner)
			const told = `SELECT count(*) FROM notifications WHERE kind = 'repeticion' AND user_id = $1`
			if n := e.count(t, told, carla.ID); n != 1 {
				t.Fatalf("avisos a quien mantiene: %d", n)
			}
			if n := e.count(t, told, e.ana.ID); n != 0 {
				t.Fatalf("avisos a quien ya no puede: %d", n)
			}
			if n := e.count(t, `SELECT count(*) FROM notifications WHERE kind = 'repeticion' AND (title ILIKE '%ana%' OR title ILIKE '%suspend%' OR title ILIKE '%desactiv%')`); n != 0 {
				t.Fatal("el aviso dice algo de la cuenta")
			}
		})
	}
}

func TestRepetidoAsignaAQuienCambioDeNombre(t *testing.T) {
	e := setup(t)
	catalog := issues.Catalog{BlankEnabled: true, Templates: []issues.Template{{Slug: "ronda", Name: "Ronda", Kind: "issue", Assignees: []string{"@anita"}}}}
	e.svc.Catalog = func(context.Context, store.Project) (issues.Catalog, error) { return catalog, nil }
	e.exec(t, `INSERT INTO renamed_names (kind, slug, subject) VALUES ('user', 'anita', $1)`, e.ana.ID)
	in := weekly
	in.Template, in.Body = "ronda", "" // con plantilla, el texto sale de ella
	e.recur(t, authz.ActorOf(e.ana), in)
	e.due(t)
	if got := e.tick(t); got != 1 {
		t.Fatalf("no creó: %d", got)
	}
	if n := e.count(t, `SELECT count(*) FROM issue_assignees WHERE name = 'ana'`); n != 1 {
		t.Fatalf("la plantilla escribe el nombre de antes y no se asignó: %d", n)
	}
}

// Una plantilla que está y no se pudo leer no apaga el repetido: se vuelve a intentar.
func TestRepetidoNoSeApagaSiNoPudoLeerLaPlantilla(t *testing.T) {
	e := setup(t)
	whole := issues.Catalog{BlankEnabled: true, Templates: []issues.Template{{Slug: "ronda", Name: "Ronda", Kind: "issue"}}}
	catalog := whole
	e.svc.Catalog = func(context.Context, store.Project) (issues.Catalog, error) { return catalog, nil }
	in := weekly
	in.Template, in.Body = "ronda", ""
	e.recur(t, authz.ActorOf(e.ana), in)
	catalog = issues.Catalog{BlankEnabled: true, Unread: []string{"ronda"}}
	e.due(t)
	if got := e.tick(t); got != 0 {
		t.Fatalf("creó sin la plantilla: %d", got)
	}
	if n := e.count(t, `SELECT count(*) FROM recurring_issues WHERE enabled`); n != 1 {
		t.Fatal("se apagó por no poder leerla")
	}
	catalog = whole
	if got := e.tick(t); got != 1 {
		t.Fatalf("al poder leerla: %d", got)
	}
}
