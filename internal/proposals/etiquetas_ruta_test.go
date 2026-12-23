package proposals_test

import (
	"errors"
	"slices"
	"strconv"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/labels"
	"jighub/internal/proposals"
)

// Cada propuesta recibe las etiquetas de las rutas que toca; la que alguien quita no vuelve con otra versión, y las reglas las
// cambia solo una persona.
func TestEtiquetasPorRuta(t *testing.T) {
	e := newRealEnv(t, map[string]string{"docs/a.md": "uno\n", "main.go": "package main\n"}, nil)
	lb := labels.New(e.q, e.cs)
	e.svc.SetLabels(lb)
	cp := e.svc.Project(e.ctx, e.p)
	for _, name := range []string{"guías", "go"} {
		if _, err := lb.Create(e.ctx, cp, false, labels.Input{Name: name, Color: "#336699"}); err != nil {
			t.Fatal(err)
		}
	}
	agent := e.carmen
	agent.Kind = "agent"
	if err := e.svc.SetLabelRules(e.ctx, e.p, agent, "docs/** = guías"); !errors.Is(err, proposals.ErrAgentPathRules) {
		t.Fatalf("un agente no las cambia: %v", err)
	}
	if err := e.svc.SetLabelRules(e.ctx, e.p, e.carmen, "docs/** = no-existe"); err == nil {
		t.Fatal("una etiqueta que no existe debe rechazarse")
	}
	if err := e.svc.SetLabelRules(e.ctx, e.p, e.carmen, "docs/** = guías\n*.go = go"); err != nil {
		t.Fatal(err)
	}
	pr := e.propose("Toca docs", map[string]string{"docs/a.md": "dos\n"})
	key := strconv.Itoa(pr.Number)
	names := func() []string {
		got, err := lb.ForSubjects(e.ctx, cp, "proposal", []string{key})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, l := range got[key] {
			out = append(out, l.Name)
		}
		return out
	}
	if got := names(); !slices.Equal(got, []string{"guías"}) {
		t.Fatalf("al abrir: %v", got)
	}
	all, err := lb.ForSubjects(e.ctx, cp, "proposal", []string{key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lb.Remove(e.ctx, proposals.Subject(cp, pr.Number), all[key][0].ID, conv.Actor{Kind: "user", UserID: &e.carmen.ID, Name: e.carmen.Handle}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, proposals.Input{Files: []proposals.FileInput{
		{Path: "docs/a.md", Content: []byte("tres\n")}, {Path: "main.go", Content: []byte("package main // x\n")}}}); err != nil {
		t.Fatal(err)
	}
	if got := names(); !slices.Equal(got, []string{"go"}) {
		t.Fatalf("con la versión nueva: %v", got)
	}
}
