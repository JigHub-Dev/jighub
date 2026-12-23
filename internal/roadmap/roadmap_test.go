package roadmap_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/issues"
	"jighub/internal/releases"
	"jighub/internal/roadmap"
)

func day(s string) *time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return &t
}

func hito(title, state string, due, closed *time.Time, open, done int) issues.Milestone {
	return issues.Milestone{ID: uuid.New(), Title: title, State: state, Due: due, ClosedAt: closed, Open: open, Closed: done}
}

func TestBuild(t *testing.T) {
	now := *day("2026-12-22")
	r := roadmap.Build([]roadmap.Project{
		{Org: "o", Slug: "a", Base: "/o/a", Milestones: []issues.Milestone{
			hito("tarde", "open", day("2026-11-30"), nil, 1, 1),
			hito("marzo", "open", day("2027-03-01"), nil, 4, 0),
			hito("enero", "open", day("2027-01-15"), nil, 0, 0),
			hito("algún día", "open", nil, nil, 2, 0),
			hito("v1.0", "closed", day("2026-10-01"), day("2026-10-05"), 0, 3),
			hito("importado", "closed", nil, nil, 0, 1),
		}, Versions: []releases.Listed{
			{Release: releases.Release{Tag: "V1.0", Title: "Primera", Tx: 40, Published: *day("2026-10-06")}, Changes: 40, Tasks: 7},
		}, Pending: &roadmap.RoadmapPending{Project: "a", SinceTag: "V1.0", Changes: 3}},
		{Org: "o", Slug: "b", Base: "/o/b", Milestones: []issues.Milestone{hito("antes", "open", day("2026-09-01"), nil, 1, 0)},
			Versions: []releases.Listed{{Release: releases.Release{Tag: "0.1", Published: *day("2026-12-01")}}},
			Pending:  &roadmap.RoadmapPending{Project: "b"}},
	}, now)

	if len(r.Overdue) != 2 || r.Overdue[0].Title != "antes" || r.Overdue[1].Title != "tarde" || r.Overdue[1].Percent != 50 {
		t.Fatalf("vencidos, del más antiguo al más reciente: %+v", r.Overdue)
	}
	if len(r.Upcoming) != 2 || r.Upcoming[0].Label() != "enero de 2027" || r.Upcoming[1].Month != "2027-03" {
		t.Fatalf("lo que viene, por meses: %+v", r.Upcoming)
	}
	if len(r.Undated) != 1 || r.Undated[0].Title != "algún día" {
		t.Fatalf("sin fecha: %+v", r.Undated)
	}
	if len(r.Delivered) != 2 || r.Delivered[0].Month != "2026-12" || r.Delivered[1].Month != "2026-10" {
		t.Fatalf("entregado, lo último primero: %+v", r.Delivered)
	}
	oct := r.Delivered[1]
	if len(oct.Versions) != 1 || oct.Versions[0].URL != "/o/a/versiones/V1.0" || len(oct.Milestones) != 1 || oct.Milestones[0].Version != "V1.0" {
		t.Fatalf("la versión y el hito que se llama como ella: %+v", oct)
	}
	if len(r.Pending) != 1 || r.Pending[0].Project != "a" {
		t.Fatalf("en camino solo lo que tiene cambios: %+v", r.Pending)
	}
	if r.Undated[0].ForecastOn != nil || r.Upcoming[1].Milestones[0].Late {
		t.Fatalf("sin cierres recientes no hay previsión: %+v", r.Undated)
	}
	if r.Truncated || r.Empty() {
		t.Fatal("ni recortada ni vacía")
	}
}

func TestBuildRecortaLosCerrados(t *testing.T) {
	var ms []issues.Milestone
	for i := range roadmap.MaxClosed + 3 {
		at := day("2026-01-01").AddDate(0, 0, i)
		ms = append(ms, hito("h"+strconv.Itoa(i), "closed", nil, &at, 0, 1))
	}
	r := roadmap.Build([]roadmap.Project{{Org: "o", Slug: "a", Base: "/o/a", Milestones: ms}}, *day("2026-12-22"))
	if !r.Truncated || len(r.Delivered) != 1 || len(r.Delivered[0].Milestones) != roadmap.MaxClosed {
		t.Fatalf("solo los últimos cerrados: %v %+v", r.Truncated, r.Delivered)
	}
	if !roadmap.Build(nil, *day("2026-12-22")).Empty() {
		t.Fatal("sin proyectos, vacía")
	}
}
