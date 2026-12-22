package community_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

func keys(bs []community.Badge) map[string]community.Badge {
	out := map[string]community.Badge{}
	for _, b := range bs {
		out[b.Key] = b
	}
	return out
}

// Cada regla se prueba sola, sin base de datos: justo en el umbral y un paso antes.
func TestEvalBadgesRules(t *testing.T) {
	created := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	base := community.BadgeFacts{Person: true, CreatedAt: created}

	// Sin hechos solo queda «Cuenta desde», que es un dato y no un mérito.
	got := keys(community.EvalBadges(base))
	if len(got) != 1 || got["cuenta-desde"].Detail != "21 dic 2026" {
		t.Fatalf("solo la antigüedad: %+v", got)
	}

	f := base
	f.Others = community.OthersLands{Kept: 1, Projects: 1, First: created}
	if b, ok := keys(community.EvalBadges(f))["aporta-a-ajenos"]; !ok || b.Detail != "1 land sigue en 1 proyecto que no son suyos" {
		t.Fatalf("aporta a ajenos con un solo land: %+v", b)
	}
	f.Others = community.OthersLands{Kept: 12, Projects: 3}
	if b := keys(community.EvalBadges(f))["aporta-a-ajenos"]; b.Detail != "12 lands siguen en 3 proyectos que no son suyos" {
		t.Fatalf("detalle: %q", b.Detail)
	}

	f = base
	f.Stats = community.PersonStats{Judged: 99}
	if _, ok := keys(community.EvalBadges(f))["sin-revertidos"]; ok {
		t.Error("99 lands verificados no bastan")
	}
	f.Stats = community.PersonStats{Judged: 100}
	if b, ok := keys(community.EvalBadges(f))["sin-revertidos"]; !ok || b.Detail != "0 revertidos en 100 lands verificados" {
		t.Errorf("100 lands verificados sin revertidos: %+v", b)
	}
	f.Stats = community.PersonStats{Judged: 500, Reverted: 1}
	if _, ok := keys(community.EvalBadges(f))["sin-revertidos"]; ok {
		t.Error("un solo revertido la quita")
	}

	f = base
	f.SustainedIDs = []uuid.UUID{uuid.New()}
	if b := keys(community.EvalBadges(f))["verde-sostenido"]; b.Detail != "1 proyecto con 30 días en verde" {
		t.Errorf("verde sostenido: %+v", b)
	}

	f = base
	f.Merged = 2
	if b := keys(community.EvalBadges(f))["propuesta-unida"]; b.Detail != "2 propuestas unidas" {
		t.Errorf("propuestas: %+v", b)
	}

	f = base
	f.Agents, f.AgentKept = 2, 9
	if _, ok := keys(community.EvalBadges(f))["responsable-de-agentes"]; ok {
		t.Error("9 lands de agentes no bastan")
	}
	f.AgentKept = 10
	if b := keys(community.EvalBadges(f))["responsable-de-agentes"]; b.Detail != "2 agentes con 10 lands que siguen" {
		t.Errorf("responsable: %+v", b)
	}
	f.Person = false // un agente no responde por agentes
	if _, ok := keys(community.EvalBadges(f))["responsable-de-agentes"]; ok {
		t.Error("solo las personas responden por agentes")
	}
}

// La definición vive en un solo sitio: cada insignia con su regla escrita, sin repetirse.
func TestBadgeRulesAreWrittenOnce(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range community.BadgeRules() {
		if r.Key == "" || r.Name == "" || len(r.Rule) < 40 || seen[r.Key] {
			t.Errorf("regla mal escrita o repetida: %+v", r)
		}
		seen[r.Key] = true
	}
	if len(seen) != 6 {
		t.Errorf("insignias definidas: %d", len(seen))
	}
}

func (e *env) badgeScope(who store.User, family []store.User, visible, own []uuid.UUID) community.BadgeScope {
	return community.BadgeScope{Who: who, Family: family, Visible: visible, Own: own, AsPerson: who.Kind != "agent"}
}

// Los lands en proyectos propios no cuentan como aporte; los de proyectos ajenos sí, con el primero y su fecha.
func TestBadgeFactsOthersAndOwn(t *testing.T) {
	e := newEnv(t)
	otra, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	ajeno, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: otra.ID, Slug: "ajeno", Name: "ajeno", JigdProject: "ajeno", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	// Cien lands en un proyecto propio no dan ningún aporte; dos en el ajeno sí (uno revertido no cuenta).
	for i := int64(1); i <= 100; i++ {
		e.land(t, e.proj, i, "robot-ana", "ana", "mio", time.Duration(200-i)*time.Hour)
	}
	e.land(t, ajeno, 1, "ana", "", "otra", 30*24*time.Hour)
	e.land(t, ajeno, 2, "robot-ana", "ana", "otra", 20*24*time.Hour)
	e.land(t, ajeno, 3, "ana", "", "otra", 10*24*time.Hour)
	e.revert(t, ajeno, 4, 3)

	fam, _ := e.svc.Family(e.ctx, e.ana.ID)
	f, err := e.svc.BadgeFacts(e.ctx, e.badgeScope(e.ana, fam, []uuid.UUID{e.proj.ID, ajeno.ID}, []uuid.UUID{e.proj.ID}))
	if err != nil {
		t.Fatal(err)
	}
	if f.Others.Kept != 2 || f.Others.Projects != 1 || f.Others.FirstIn != ajeno.ID || f.Others.FirstTx != 1 || f.Others.First.IsZero() {
		t.Fatalf("aporte ajeno: %+v", f.Others)
	}
	if f.Stats.Kept != 102 || f.Stats.Reverted != 1 {
		t.Fatalf("cifras: %+v", f.Stats)
	}
	// Sin declarar nada como propio, el proyecto de ana también cuenta.
	f2, _ := e.svc.BadgeFacts(e.ctx, e.badgeScope(e.ana, fam, []uuid.UUID{e.proj.ID, ajeno.ID}, nil))
	if f2.Others.Kept != 102 || f2.Others.Projects != 2 {
		t.Fatalf("sin proyectos propios: %+v", f2.Others)
	}
	// Quien mira solo suma lo que ve.
	f3, _ := e.svc.BadgeFacts(e.ctx, e.badgeScope(e.ana, fam, []uuid.UUID{e.proj.ID}, []uuid.UUID{e.proj.ID}))
	if f3.Others.Kept != 0 {
		t.Fatalf("lo que no se ve no cuenta: %+v", f3.Others)
	}
	// Agentes: la persona responde por robot-ana, que suma 101 lands que siguen entre los dos proyectos (uno ajeno, 100 propio).
	if f.Agents != 1 || f.AgentKept != 101 {
		t.Fatalf("agentes: %d con %d lands", f.Agents, f.AgentKept)
	}
	if f.CreatedAt.IsZero() {
		t.Error("la antigüedad sale de la cuenta")
	}
}

func TestBadgeFactsMergedProposalsAndSustainedGreen(t *testing.T) {
	e := newEnv(t)
	if err := e.svc.AddMark(e.ctx, e.ana.ID, "propuesta-unida", 5, &e.proj.ID, "p1", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMark(e.ctx, e.ana.ID, "spam", -10, nil, "x", "", nil); err != nil {
		t.Fatal(err)
	}
	// Verde sostenido: 6 lands recientes, verificador observado desde hace 40 días, siempre en verde, última corrida de ayer.
	for i := int64(1); i <= 6; i++ {
		e.land(t, e.proj, i, "ana", "", "t", time.Duration(i)*24*time.Hour)
	}
	for _, ago := range []time.Duration{40, 28, 20, 10, 5, 1} {
		e.run(t, e.proj, ago*24*time.Hour, true, 6)
	}
	fam, _ := e.svc.Family(e.ctx, e.ana.ID)
	f, err := e.svc.BadgeFacts(e.ctx, e.badgeScope(e.ana, fam, []uuid.UUID{e.proj.ID}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if f.Merged != 1 {
		t.Errorf("solo cuenta la marca de propuesta unida: %d", f.Merged)
	}
	if len(f.SustainedIDs) != 1 || f.SustainedIDs[0] != e.proj.ID {
		t.Fatalf("verde sostenido: %+v", f.SustainedIDs)
	}
	got := keys(community.EvalBadges(f))
	for _, k := range []string{"verde-sostenido", "propuesta-unida", "cuenta-desde", "aporta-a-ajenos"} {
		if _, ok := got[k]; !ok {
			t.Errorf("falta %s: %+v", k, got)
		}
	}

	// Una sola corrida en rojo dentro de los 30 días lo quita.
	e.run(t, e.proj, 3*24*time.Hour, false, 6)
	f, _ = e.svc.BadgeFacts(e.ctx, e.badgeScope(e.ana, fam, []uuid.UUID{e.proj.ID}, nil))
	if len(f.SustainedIDs) != 0 {
		t.Errorf("un rojo en los 30 días quita el verde sostenido: %+v", f.SustainedIDs)
	}
}

func TestBadgeSustainedGreenNeedsHistoryRunsAndFreshness(t *testing.T) {
	e := newEnv(t)
	fam, _ := e.svc.Family(e.ctx, e.ana.ID)
	scope := e.badgeScope(e.ana, fam, []uuid.UUID{e.proj.ID}, nil)
	for i := int64(1); i <= 6; i++ {
		e.land(t, e.proj, i, "ana", "", "t", time.Duration(i)*24*time.Hour)
	}
	sustained := func() int {
		f, err := e.svc.BadgeFacts(e.ctx, scope)
		if err != nil {
			t.Fatal(err)
		}
		return len(f.SustainedIDs)
	}
	// Un verificador observado hace solo 10 días no prueba 30 días de verde.
	for _, ago := range []time.Duration{10, 8, 6, 4, 2, 1} {
		e.run(t, e.proj, ago*24*time.Hour, true, 6)
	}
	if sustained() != 0 {
		t.Error("sin 30 días de historia no hay insignia")
	}
	// Con historia pero un verificador parado hace una semana tampoco.
	e2 := newEnv(t)
	fam2, _ := e2.svc.Family(e2.ctx, e2.ana.ID)
	for i := int64(1); i <= 6; i++ {
		e2.land(t, e2.proj, i, "ana", "", "t", time.Duration(i)*24*time.Hour)
	}
	for _, ago := range []time.Duration{60, 50, 40, 35, 31, 25, 20} {
		e2.run(t, e2.proj, ago*24*time.Hour, true, 6)
	}
	f, _ := e2.svc.BadgeFacts(e2.ctx, e2.badgeScope(e2.ana, fam2, []uuid.UUID{e2.proj.ID}, nil))
	if len(f.SustainedIDs) != 0 {
		t.Error("un verificador parado hace más de 3 días no sostiene el verde")
	}
}
