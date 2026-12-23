package roadmap

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/issues"
)

func TestAgruparHitosDeOrganizacion(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	day := func(s string) *time.Time {
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return &d
	}
	ms := func(title, state string, due *time.Time, open, closed int) issues.Milestone {
		return issues.Milestone{ID: uuid.New(), Title: title, State: state, Due: due, Open: open, Closed: closed}
	}
	projects := []Project{
		{Slug: "web", Base: "/a/web", Milestones: []issues.Milestone{ms("V1", "closed", day("2027-02-01"), 0, 3), ms("viejo", "closed", nil, 0, 1)}},
		{Slug: "api", Base: "/a/api", Milestones: []issues.Milestone{ms("v1", "open", day("2027-01-10"), 1, 0), ms("luego", "open", nil, 2, 0)}},
	}
	got := GroupMilestones(projects, "", now)
	if len(got) != 3 || got[0].Title != "v1" || got[1].Title != "luego" || got[2].Title != "viejo" {
		t.Fatalf("orden: %+v", got)
	}
	v1 := got[0]
	if v1.State != "open" || v1.Open != 1 || v1.Closed != 3 || v1.Percent != 75 || !v1.DueDiffers {
		t.Fatalf("v1: %+v", v1)
	}
	if v1.DueOn == nil || *v1.DueOn != "2027-01-10" {
		t.Fatalf("la fecha es la del abierto: %v", v1.DueOn)
	}
	if v1.Projects[0].Project != "api" || v1.Projects[1].Project != "web" {
		t.Fatalf("proyectos por nombre: %+v", v1.Projects)
	}
	if open := GroupMilestones(projects, "open", now); len(open) != 2 {
		t.Fatalf("solo abiertos: %+v", open)
	}
}

func TestCambioDeHitoDeOrganizacion(t *testing.T) {
	s := func(v string) *string { return &v }
	for name, c := range map[string]OrgMilestoneChange{
		"acción desconocida":  {Action: "borrar", Title: "v1"},
		"sin título":          {Action: MilestoneClose},
		"editar sin nada":     {Action: MilestoneEdit, Title: "v1"},
		"fecha mala":          {Action: MilestoneEdit, Title: "v1", DueOn: s("mañana")},
		"crear sin proyectos": {Action: MilestoneCreate, Title: "v1"},
		"título nuevo vacío":  {Action: MilestoneEdit, Title: "v1", NewTitle: s(" ")},
	} {
		if err := c.Check(0); err == nil {
			t.Errorf("%s: se aceptó", name)
		}
	}
	if err := (OrgMilestoneChange{Action: MilestoneCreate, Title: "v1", DueOn: s("2027-01-01")}).Check(1); err != nil {
		t.Fatal(err)
	}
}
