package issues_test

import (
	"context"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

func TestParseEstimate(t *testing.T) {
	for _, c := range []struct {
		scale, in string
		want      int32 // -1: sin estimación
		err       error
	}{
		{issues.EstimatePoints, "5", 5, nil},
		{issues.EstimatePoints, " 3.0 ", 3, nil},
		{issues.EstimatePoints, "0", 0, nil},
		{issues.EstimatePoints, "", -1, nil},
		{issues.EstimatePoints, "M", 0, issues.ErrEstimate},
		{issues.EstimatePoints, "1000", 0, issues.ErrEstimate},
		{issues.EstimatePoints, "-1", 0, issues.ErrEstimate},
		{issues.EstimatePoints, "2.5", 0, issues.ErrEstimate},
		{issues.EstimateSizes, "m", 3, nil},
		{issues.EstimateSizes, "13", 13, nil},
		{issues.EstimateSizes, "4", 0, issues.ErrEstimate},
		{"", "3", 0, issues.ErrEstimatesOff},
	} {
		v, err := issues.ParseEstimate(c.scale, c.in)
		if err != c.err {
			t.Fatalf("%s %q: err = %v", c.scale, c.in, err)
		}
		if err != nil {
			continue
		}
		got := int32(-1)
		if v != nil {
			got = *v
		}
		if got != c.want {
			t.Fatalf("%s %q = %d", c.scale, c.in, got)
		}
	}
	if issues.EstimateLabel(issues.EstimateSizes, 5) != "L" || issues.EstimateLabel(issues.EstimateSizes, 4) != "4" || issues.EstimateText("4") != "4 pt" {
		t.Fatal("etiquetas de estimación")
	}
}

func TestEstimateQuery(t *testing.T) {
	three, eight := 3, 8
	for _, c := range []struct {
		q    string
		v    *int
		want bool
	}{
		{"estimacion:3", &three, true},
		{"estimacion:M", &three, true},
		{"estimacion:>3", &three, false},
		{"estimacion:>3", &eight, true},
		{"estimacion:2..5", &three, true},
		{"estimacion:<=S", &three, false},
		{"estimacion:*", nil, false},
		{"sin:estimacion", nil, true},
		{"sin:estimacion", &three, false},
		{"estimacion:ninguna", nil, true},
	} {
		if got := issues.ParseQuery(c.q).MatchEstimate(c.v); got != c.want {
			t.Fatalf("%q con %v = %v", c.q, c.v, got)
		}
		again := issues.ParseQuery(issues.ParseQuery(c.q).String())
		if got := again.MatchEstimate(c.v); got != c.want {
			t.Fatalf("%q no sobrevive a escribirse: %q", c.q, issues.ParseQuery(c.q).String())
		}
	}
}

func TestEstimatesOnIssuesAndMilestones(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	ana := conv.User(e.ana.ID, "ana")
	if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Sin escala", Estimate: "3"}); err != issues.ErrEstimatesOff {
		t.Fatalf("estimar apagado: %v", err)
	}
	if err := e.svc.SetEstimateScale(ctx, e.cp, "horas"); err != issues.ErrEstimateScale {
		t.Fatalf("escala rara: %v", err)
	}
	if err := e.svc.SetEstimateScale(ctx, e.cp, issues.EstimatePoints); err != nil {
		t.Fatal(err)
	}
	m, err := e.svc.CreateMilestone(ctx, e.cp, ana, issues.MilestoneInput{Title: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Grande", MilestoneID: &m.ID, Estimate: "8"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Chico", MilestoneID: &m.ID, Estimate: "2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Sin estimar", MilestoneID: &m.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Close(ctx, e.cp, a.Number, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	ms, err := e.svc.Milestones(ctx, e.cp)
	if err != nil || len(ms) != 1 || !ms[0].Estimates || ms[0].PointsTotal != 10 || ms[0].PointsDone != 8 || ms[0].Unestimated != 1 {
		t.Fatalf("hitos = %+v %v", ms, err)
	}
	res, err := e.svc.List(ctx, e.cp, issues.ParseQuery("is:open estimacion:>1 orden:estimacion"))
	if err != nil || res.Total != 1 || len(res.Items) != 1 || res.Items[0].Number != b.Number || res.Items[0].EstimateLabel != "2" {
		t.Fatalf("filtro = %+v %v", res, err)
	}
	if res, err = e.svc.List(ctx, e.cp, issues.ParseQuery("sin:estimacion")); err != nil || res.Total != 1 {
		t.Fatalf("sin estimar = %+v %v", res, err)
	}

	// En tallas los mismos puntos se leen como talla; apagadas, no se ven pero siguen ahí.
	if err := e.svc.SetEstimateScale(ctx, e.cp, issues.EstimateSizes); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.Load(ctx, e.cp, b.Number)
	if err != nil || got.EstimateLabel != "S" {
		t.Fatalf("talla = %+v %v", got, err)
	}
	if err := e.svc.SetEstimateScale(ctx, e.cp, ""); err != nil {
		t.Fatal(err)
	}
	if got, err = e.svc.Load(ctx, e.cp, b.Number); err != nil || got.Estimate != nil || got.EstimateLabel != "" {
		t.Fatalf("apagadas = %+v %v", got, err)
	}
	if err := e.svc.SetEstimate(ctx, e.cp, b.Number, ana, "5"); err != issues.ErrEstimatesOff {
		t.Fatalf("poner apagadas: %v", err)
	}
	if err := e.svc.SetEstimateScale(ctx, e.cp, issues.EstimatePoints); err != nil {
		t.Fatal(err)
	}

	// Al transferir, la estimación se va con el issue.
	_, ocp := e.second(t)
	if err := e.svc.SetEstimateScale(ctx, ocp, issues.EstimatePoints); err != nil {
		t.Fatal(err)
	}
	moved, err := e.svc.Transfer(ctx, e.cp, b.Number, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	if got, err = e.svc.Load(ctx, ocp, moved.Issue.Number); err != nil || got.EstimateLabel != "2" {
		t.Fatalf("transferido = %+v %v", got, err)
	}
}
