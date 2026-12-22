package proposals_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

type lineaDeUnion struct {
	accion  string
	actor   uuid.UUID
	token   *uuid.UUID
	ip      string
	detalle string
}

func uniones(t *testing.T, pool *pgxpool.Pool) []lineaDeUnion {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT action, actor_id, token_id, ip, detail::text FROM audit_events
		WHERE action IN ('proposal.merged', 'proposal.landed_unmarked') ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []lineaDeUnion
	for rows.Next() {
		var l lineaDeUnion
		if err := rows.Scan(&l.accion, &l.actor, &l.token, &l.ip, &l.detalle); err != nil {
			t.Fatal(err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// noSeMarca hace que la base rechace marcar propuestas como unidas, hasta que se llame a lo que devuelve.
func noSeMarca(t *testing.T, pool *pgxpool.Pool) func() {
	t.Helper()
	run := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}
	run(`CREATE FUNCTION no_marcar() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'base caída'; END $$`)
	run(`CREATE TRIGGER no_marcar BEFORE UPDATE ON proposals FOR EACH ROW WHEN (NEW.state = 'merged') EXECUTE FUNCTION no_marcar()`)
	return func() { run(`DROP TRIGGER no_marcar ON proposals`) }
}

// Unir queda en la auditoría de la organización con quién y dónde, y sin el título ni el contenido.
func TestUnirQuedaEnLaAuditoria(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, readme("para auditar"))
	if err != nil {
		t.Fatal(err)
	}
	fj.landErr = errors.New("jig caído")
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); err == nil {
		t.Fatal("el land fallaba")
	}
	if got := uniones(t, pool); len(got) != 0 {
		t.Fatalf("una unión fallida consta: %+v", got)
	}
	fj.landErr = nil
	// Como llega de la API: con el actor del token y la dirección de la petición.
	tokenID := uuid.New()
	peticion := audit.WithIP(authz.WithActor(ctx, func() authz.Actor {
		a := authz.ActorOf(carmen)
		a.Token = &authz.TokenScope{ID: tokenID}
		return a
	}), "203.0.113.9")
	if _, err := svc.Merge(peticion, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); err != nil {
		t.Fatal(err)
	}
	if got := uniones(t, pool); len(got) != 1 || got[0].accion != audit.ProposalMerged || got[0].token == nil || *got[0].token != tokenID || got[0].ip != "203.0.113.9" {
		t.Fatalf("líneas: %+v", got)
	}
	var org, actor uuid.UUID
	var resource, detail string
	err = pool.QueryRow(ctx, "SELECT org_id, actor_id, resource_id, detail::text FROM audit_events WHERE action = 'proposal.merged'").
		Scan(&org, &actor, &resource, &detail)
	if err != nil {
		t.Fatal(err)
	}
	if org != p.OrgID || actor != carmen.ID || resource != "app" {
		t.Fatalf("org %s, actor %s, recurso %q", org, actor, resource)
	}
	for _, want := range []string{`"propuesta": 1`, `"proyecto": "app"`, `"tx": `} {
		if !strings.Contains(detail, want) {
			t.Errorf("falta %s en %s", want, detail)
		}
	}
	if strings.Contains(detail, "README") || strings.Contains(detail, "para auditar") {
		t.Errorf("el detalle lleva contenido: %s", detail)
	}
}

// Retenida por una zona no consta como unida. Al entrar, el repaso que la marca la anota: una vez, a nombre de quien pulsó
// «Unir» y sin el token ni la dirección de quien disparó la pasada, aunque la marca falle antes y la pasada se repita.
func TestUnionRetenidaConstaAlMarcarse(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, readme("zona"))
	if err != nil {
		t.Fatal(err)
	}
	fj.holdBy = "A1"
	if res, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); err != nil || !res.Pending {
		t.Fatalf("retener: %+v %v", res, err)
	}
	if got := uniones(t, pool); len(got) != 0 {
		t.Fatalf("retenida y ya consta: %+v", got)
	}
	tx := fj.tips["app"] + 1
	fj.seed("app", map[string]string{"README.md": "# app\nzona\n"})
	fj.approvals["A1"] = jigd.Approval{ID: "A1", State: "landed", Tx: &tx}
	otra := audit.WithIP(authz.WithActor(ctx, func() authz.Actor { return authz.ActorOf(ana) }), "198.51.100.7")
	marcar := noSeMarca(t, pool)
	if _, err := svc.Reconcile(otra, p); err == nil {
		t.Fatal("la marca fallaba")
	}
	if got := uniones(t, pool); len(got) != 0 {
		t.Fatalf("sigue pendiente y ya consta: %+v", got)
	}
	marcar()
	for range 2 {
		if _, err := svc.Reconcile(otra, p); err != nil {
			t.Fatal(err)
		}
	}
	got := uniones(t, pool)
	if len(got) != 1 || got[0].accion != audit.ProposalMerged || got[0].actor != carmen.ID || got[0].ip != "" || got[0].token != nil {
		t.Fatalf("líneas: %+v", got)
	}
}

// Entró en jig y la base no deja marcarla: consta, sin decir que quedó unida.
func TestUnionSinMarcarPorFalloDeLaBaseConsta(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, readme("sin marca"))
	if err != nil {
		t.Fatal(err)
	}
	noSeMarca(t, pool)
	if res, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); err == nil || res.Tx == 0 {
		t.Fatalf("la marca fallaba tras entrar: %+v %v", res, err)
	}
	got := uniones(t, pool)
	if len(got) != 1 || got[0].accion != audit.ProposalLandedUnmarked || got[0].actor != carmen.ID {
		t.Fatalf("líneas: %+v", got)
	}
	if strings.Contains(got[0].detalle, "README") || strings.Contains(got[0].detalle, "sin marca") {
		t.Fatalf("el detalle lleva contenido: %s", got[0].detalle)
	}
}

// Igual si se cerró mientras jig la entraba.
func TestUnionSinMarcarPorCierreALaVezConsta(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer") // unir pide poder hacer land
	pr, err := svc.Create(ctx, p, ana, readme("carrera"))
	if err != nil {
		t.Fatal(err)
	}
	by, why := "ana", "manual"
	fj.beforeLand = func() {
		if _, err := store.New(pool).CloseProposal(ctx, store.CloseProposalParams{ProjectID: p.ID, Number: int32(pr.Number), ClosedBy: &by, CloseReason: &why}); err != nil {
			t.Error(err)
		}
	}
	if res, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); err != nil || res.Tx == 0 {
		t.Fatalf("unir: %+v %v", res, err)
	}
	if got := uniones(t, pool); len(got) != 1 || got[0].accion != audit.ProposalLandedUnmarked {
		t.Fatalf("líneas: %+v", got)
	}
}
