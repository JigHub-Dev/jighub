package proposals_test

import (
	"errors"
	"slices"
	"testing"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// La excepción de quien sugirió contra un jigd de verdad, con un solo mantenedor (carmen), visto bueno y revisión exigidos.

func (e *realEnv) exigirRevision() {
	e.t.Helper()
	if err := e.svc.SaveReviewSettings(e.ctx, e.p, e.carmen, proposals.ReviewSettings{Required: true}); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, "INSERT INTO project_rules (project_id, require_review) VALUES ($1, true)", e.p.ID); err != nil {
		e.t.Fatal(err)
	}
}

// sugerida es una propuesta de ana con una sugerencia de carmen ya aplicada (versión 2).
func (e *realEnv) sugerida(path, from, to string) proposals.Proposal {
	e.t.Helper()
	pr := e.propose("Con sugerencia", map[string]string{path: from + "\n"})
	next, err := e.svc.ApplySuggestion(e.ctx, e.p, e.ana, pr.Number, pr.Rev,
		proposals.Suggestion{Path: path, At: uint64(pr.Rev), Line: 1, Original: from, Lines: []string{to}, By: "carmen"})
	if err != nil {
		e.t.Fatal(err)
	}
	return next
}

func (e *realEnv) visto(u store.User, pr proposals.Proposal) proposals.Verdict {
	e.t.Helper()
	v, err := e.svc.SubmitVerdict(e.ctx, e.p, u, pr.Number, proposals.VerdictInput{Version: pr.Rev, Verdict: proposals.VerdictApprove, Actor: authz.ActorOf(u)})
	if err != nil || !v.Counts {
		e.t.Fatalf("visto bueno de %s: %+v %v", u.Handle, v, err)
	}
	return v
}

func (e *realEnv) firma(tx uint64) autoria.Firma {
	e.t.Helper()
	signed, err := autoria.Firmas(e.ctx, e.q, e.p.ID, []uint64{tx})
	if err != nil {
		e.t.Fatal(err)
	}
	return signed[tx]
}

func TestRealExcepcionUnSoloMantenedorQuedaUnida(t *testing.T) {
	e := newRealEnv(t, realFiles, nil)
	e.exigirRevision()
	pr := e.sugerida("README.md", "# de ana", "# de ana, mejor")
	if !e.visto(e.carmen, pr).BySuggestion {
		t.Fatal("por la excepción")
	}
	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, pr.Rev)
	if err != nil || res.Pending {
		t.Fatalf("unir: %+v %v", res, err)
	}
	got, _ := e.svc.Get(e.ctx, e.p, pr.Number)
	if got.State != proposals.StateMerged || e.cat("", "README.md") != "# de ana, mejor\n" || !slices.Equal(e.firma(got.MergedTx).AprobadaPorSugerencia, []string{"carmen"}) {
		t.Fatalf("unida y dicho quién la aprobó: %+v", got)
	}
}

var conZona = map[string]string{
	"seg/clave.txt": "x\n",
	"jig.toml":      "[[approval.zones]]\nname = \"segura\"\npaths = [\"seg/**\"]\n",
}

// La zona: la une beto (entra cambios, no aprueba zonas) y la decide carmen, que sugirió y es la única que puede.
func TestRealExcepcionEnZonaProtegida(t *testing.T) {
	e := newRealEnv(t, conZona, nil)
	beto, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: e.p.OrgID, UserID: beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	e.exigirRevision()
	pr := e.sugerida("seg/clave.txt", "y", "z")
	e.visto(beto, pr)
	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", beto, pr.Number, pr.Rev)
	if err != nil || !res.Pending {
		t.Fatalf("unir con zona: %+v %v", res, err)
	}
	rule := approvals.Service{Q: e.q, Authz: authz.New(e.q), JD: e.c, Gate: e.svc.BeforeApproval}
	got, err := rule.Decide(e.ctx, authz.ActorOf(e.carmen), e.p, res.Detail, true, "", "")
	if err != nil {
		t.Fatalf("carmen decide la zona: %v", err)
	}
	if _, err := e.svc.Reconcile(e.ctx, e.p); err != nil {
		t.Fatal(err)
	}
	merged, _ := e.svc.Get(e.ctx, e.p, pr.Number)
	if merged.State != proposals.StateMerged || e.cat("", "seg/clave.txt") != "z\n" || merged.ZoneBySuggester == nil || *merged.ZoneBySuggester != e.carmen.ID {
		t.Fatalf("entra y queda dicho: %+v %+v", got, merged)
	}
	if f := e.firma(merged.MergedTx); !slices.Equal(f.AprobadaPorSugerencia, []string{"carmen"}) {
		t.Fatalf("la historia del cambio lo dice: %+v", f)
	}
	var audited int
	if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM audit_events WHERE action = 'approval.approve' AND detail->>'por_sugerencia' = 'true'").Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("la auditoría dice que fue por la excepción: %d %v", audited, err)
	}
}

// Límite que la excepción no levanta: si quien sugirió es además la única que puede unir, la zona se queda sin nadie, porque
// quien pulsa «Unir» no la aprueba ni en jighub ni en jig. Pasa igual sin sugerencia.
func TestRealExcepcionNoLevantaHaberUnido(t *testing.T) {
	e := newRealEnv(t, conZona, nil)
	e.exigirRevision()
	pr := e.sugerida("seg/clave.txt", "y", "z")
	e.visto(e.carmen, pr)
	res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, pr.Rev)
	if err != nil || !res.Pending {
		t.Fatalf("unir con zona: %+v %v", res, err)
	}
	rule := approvals.Service{Q: e.q, Authz: authz.New(e.q), JD: e.c, Gate: e.svc.BeforeApproval}
	if _, err := rule.Decide(e.ctx, authz.ActorOf(e.carmen), e.p, res.Detail, true, "", ""); !errors.Is(err, approvals.ErrOwnChange) {
		t.Fatalf("jighub: %v", err)
	}
	if _, err := e.c.Approve(e.ctx, e.p.JigdProject, res.Detail, "carmen"); !jigd.IsOwnApproval(err) {
		t.Fatalf("jig: %v", err)
	}
}
