package labels_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/labels"
	"jighub/internal/store"
)

func TestRenombrarEnLaBusqueda(t *testing.T) {
	for _, c := range []struct {
		in, want         string
		byLabel, changed bool
	}{
		{"is:open etiqueta:Fallo texto", "is:open etiqueta:bug texto", true, true},
		{"-label:fallo,ui", "-label:bug,ui", true, true},
		{`etiqueta:fallo,bug`, `etiqueta:bug`, true, true},
		{`etiqueta:ui`, `etiqueta:ui`, true, false},
		{`fallo autor:fallo no:etiqueta`, `fallo autor:fallo no:etiqueta`, false, false},
		{`etiqueta:fallo-grave`, `etiqueta:fallo-grave`, true, false},
	} {
		got, byLabel, changed := labels.RenameInSearch(c.in, "fallo", "bug")
		if got != c.want || byLabel != c.byLabel || changed != c.changed {
			t.Errorf("%q: %q %v %v", c.in, got, byLabel, changed)
		}
	}
	if got, _, _ := labels.RenameInSearch(`etiqueta:"a, b"`, "a, b", "buen primer cambio"); got != `etiqueta:"buen primer cambio"` {
		t.Errorf("con comillas: %q", got)
	}
}

func TestLasQueFaltan(t *testing.T) {
	have := []labels.Label{{Name: "Bug"}, {Name: "ui"}}
	got := labels.Missing(have, []labels.Input{{Name: "bug"}, {Name: "docs"}})
	if !reflect.DeepEqual(got, []labels.Input{{Name: "docs"}}) {
		t.Fatalf("faltan: %+v", got)
	}
}

func TestFusionar(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub", Visibility: "private"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	ls := labels.New(q, conv.New(pool, q))
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	actor := authz.ActorOf(ana)

	mk := func(name string) labels.Label {
		l, err := ls.Create(ctx, proj, false, labels.Input{Name: name, Color: "ff0000"})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	if _, err := ls.Effective(ctx, proj); err != nil { // siembra el juego de la organización
		t.Fatal(err)
	}
	old, into := mk("fallo"), mk("defecto")
	put := func(label uuid.UUID, kind, key string) {
		if _, err := q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: label, ProjectID: p.ID, SubjectKind: kind, SubjectKey: key, AppliedBy: "ana"}); err != nil {
			t.Fatal(err)
		}
	}
	put(old.ID, "issue", "1")
	put(old.ID, "issue", "2")
	put(into.ID, "issue", "2")
	put(old.ID, "land", "3")
	// Ana sigue la de origen en las discusiones: después sigue la de destino.
	if _, err := pool.Exec(ctx, `INSERT INTO discussion_follows (project_id, user_id, label_id) VALUES ($1, $2, $3)`, p.ID, ana.ID, old.ID); err != nil {
		t.Fatal(err)
	}

	exec := func(sql string, args ...any) {
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var rule, hook, filter uuid.UUID
	scan := func(dst *uuid.UUID, sql string, args ...any) {
		if err := pool.QueryRow(ctx, sql, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	scan(&rule, `INSERT INTO automation_rules (project_id, trigger, action, label_id, assignee_agent, since, seen_until)
VALUES ($1, 'labeled', 'assign', $2, 'robot', now() - interval '1 day', now()) RETURNING id`, p.ID, old.ID)
	scan(&hook, `INSERT INTO webhooks (org_id, project_id, name, url, secret_sealed, labels) VALUES ($1, $2, 'w', 'https://example.com', '\x00', $3) RETURNING id`,
		org.ID, p.ID, []string{"Fallo", "defecto", "ui"})
	scan(&filter, `INSERT INTO issue_filters (project_id, name, search) VALUES ($1, 'f', 'is:open etiqueta:fallo') RETURNING id`, p.ID)
	exec(`INSERT INTO issue_filter_alerts (filter_id, project_id, user_id, seen) VALUES ($1, $2, $3, '{1}')`, filter, p.ID, ana.ID)

	// Las de la organización no se fusionan, ni una consigo misma.
	eff, _ := ls.Effective(ctx, proj)
	var inherited labels.Label
	for _, l := range eff {
		if l.Inherited {
			inherited = l
			break
		}
	}
	if _, err := ls.Merge(ctx, proj, inherited.ID, into.ID, 0, actor, ""); !errors.Is(err, labels.ErrMergeInherited) {
		t.Fatalf("heredada: %v", err)
	}
	if _, err := ls.Merge(ctx, proj, old.ID, into.ID, 3, authz.Actor{ID: actor.ID, Kind: "agent"}, ""); !errors.Is(err, labels.ErrMergePeople) {
		t.Fatalf("un agente: %v", err)
	}
	if _, err := ls.Merge(ctx, proj, old.ID, old.ID, 3, actor, ""); !errors.Is(err, labels.ErrMergeSame) {
		t.Fatalf("consigo misma: %v", err)
	}

	plan, err := ls.PlanMerge(ctx, proj, old.ID, into.ID)
	if err != nil || plan.Uses() != 3 || plan.Issues != 2 || plan.Changes != 1 || plan.Already != 1 || plan.Rules != 1 || plan.Webhooks != 1 || plan.Filters != 1 {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	// Con otro recuento no se cambia nada.
	m, err := ls.Merge(ctx, proj, old.ID, into.ID, 2, actor, "")
	if !errors.Is(err, labels.ErrMergeConfirm) || m.Uses() != 3 {
		t.Fatalf("recuento viejo: %+v %v", m, err)
	}
	if _, err := q.GetLabel(ctx, old.ID); err != nil {
		t.Fatal("sin confirmar, la de origen sigue")
	}

	events := func() (n int) {
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM conv_events) + (SELECT count(*) FROM conv_notices)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := events()
	if _, err := ls.Merge(ctx, proj, old.ID, into.ID, 3, actor, "203.0.113.1"); err != nil {
		t.Fatal(err)
	}
	if events() != before {
		t.Fatal("fusionar no escribe en la línea de tiempo ni avisa")
	}
	if _, err := q.GetLabel(ctx, old.ID); err == nil {
		t.Fatal("la de origen debía desaparecer")
	}
	got, err := ls.ForSubjects(ctx, proj, "issue", []string{"1", "2"})
	if err != nil || len(got["1"]) != 1 || len(got["2"]) != 1 || got["1"][0].ID != into.ID || !got["1"][0].Is("fallo") {
		t.Fatalf("usos: %+v %v", got, err)
	}
	// Para varios proyectos a la vez se lee lo mismo, nombres viejos incluidos.
	across, err := ls.ForSubjectsAcross(ctx, "issue", map[uuid.UUID][]string{p.ID: {"1", "2"}, uuid.New(): {"1"}})
	if err != nil || !reflect.DeepEqual(across[p.ID], got) {
		t.Fatalf("a la vez: %+v %v", across, err)
	}
	var followed uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT label_id FROM discussion_follows WHERE project_id = $1 AND user_id = $2`, p.ID, ana.ID).Scan(&followed); err != nil || followed != into.ID {
		t.Fatalf("seguimiento: %v %v", followed, err)
	}
	var since, ready bool
	var ruleLabel uuid.UUID
	var names []string
	var search string
	if err := pool.QueryRow(ctx, `SELECT label_id, since > now() - interval '1 hour' FROM automation_rules WHERE id = $1`, rule).Scan(&ruleLabel, &since); err != nil || ruleLabel != into.ID || !since {
		t.Fatalf("regla: %v %v %v", ruleLabel, since, err)
	}
	if err := pool.QueryRow(ctx, `SELECT labels FROM webhooks WHERE id = $1`, hook).Scan(&names); err != nil || !reflect.DeepEqual(names, []string{"defecto", "ui"}) {
		t.Fatalf("webhook: %v %v", names, err)
	}
	if err := pool.QueryRow(ctx, `SELECT f.search, a.ready FROM issue_filters f JOIN issue_filter_alerts a ON a.filter_id = f.id WHERE f.id = $1`, filter).Scan(&search, &ready); err != nil ||
		search != "is:open etiqueta:defecto" || ready {
		t.Fatalf("filtro: %q %v %v", search, ready, err)
	}
	var audits int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'label.merged'`).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("auditoría: %d %v", audits, err)
	}

	// El nombre viejo se sigue encontrando hasta que el proyecto lo vuelve a usar.
	if keys, unknown, err := ls.Filter(ctx, proj, "land", []string{"fallo"}); err != nil || len(unknown) != 0 || !reflect.DeepEqual(keys, []string{"3"}) {
		t.Fatalf("filtrar por el viejo: %v %v %v", keys, unknown, err)
	}
	mk("fallo")
	got, _ = ls.ForSubjects(ctx, proj, "issue", []string{"1"})
	if got["1"][0].Is("fallo") {
		t.Fatal("con una etiqueta nueva «fallo», la de destino ya no responde por ese nombre")
	}
}

func TestAnadirLasQueFaltan(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub", Visibility: "private"})
	ls := labels.New(q, conv.New(pool, q))
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	set := []labels.Input{{Name: "bug", Color: "000000"}, {Name: "docs", Color: "000000", Description: "textos"}}
	added, err := ls.AddMissing(ctx, proj, set)
	if err != nil || !reflect.DeepEqual(added, []string{"docs"}) { // «bug» ya la hereda
		t.Fatalf("añadidas: %v %v", added, err)
	}
	if again, err := ls.AddMissing(ctx, proj, set); err != nil || len(again) != 0 {
		t.Fatalf("la segunda vez no añade: %v %v", again, err)
	}
	eff, _ := ls.Effective(ctx, proj)
	if len(eff) != len(labels.Default)+1 {
		t.Fatalf("no borra ni cambia las que había: %d", len(eff))
	}
}
