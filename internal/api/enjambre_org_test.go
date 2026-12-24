package api_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/jigd"
	"jighub/internal/panorama"
	"jighub/internal/store"
)

// GET /orgs/{org}/swarm: una fila por proyecto del que quien llama es miembro, lo que pide atención primero; de los demás no
// sale nada.
func TestEnjambreDeUnaOrganizacion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.a.SetCommunity(api.CommunityTools{Com: community.New(f.pool, f.q), Pool: f.pool})
	now := time.Now()
	green := uint64(7)
	// Leído hace más de lo que vale una lectura, y confirmado ahora: su diario no se movió.
	if err := panorama.Save(ctx, f.pool, f.pub.ID, jigd.Folders{Tip: 7, Trunk: jigd.Trunk{Tip: 7, Green: &green}}, nil, 0, 0, 0, now.Add(-2*panorama.Fresh)); err != nil {
		t.Fatal(err)
	}
	if err := panorama.Confirm(ctx, f.pool, []uuid.UUID{f.pub.ID}, now); err != nil {
		t.Fatal(err)
	}
	red := jigd.Folders{Tip: 9, Trunk: jigd.Trunk{Tip: 9, Incident: json.RawMessage(`{"id":3}`)}}
	if err := panorama.Save(ctx, f.pool, f.priv.ID, red, &jigd.Incident{ID: 3, OpenedMs: now.Add(-time.Hour).UnixMilli()}, 2, 1, 4, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO incident_owners (project_id, incident_id, user_id) VALUES ($1, 3, $2)`, f.priv.ID, f.ana.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO agent_token_usage (project_id, account_id, key, day, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens)
		VALUES ($1, $2, 'uno', $3::date, 'm', 10, 20, 0, 0)`, f.priv.ID, f.ana.ID, now.UTC().Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}

	if _, err := f.pool.Exec(ctx, `INSERT INTO held_contributions (project_id, kind, author_id, title) VALUES ($1, 'issue', $2, 'hola')`, f.priv.ID, f.beto.ID); err != nil {
		t.Fatal(err)
	}

	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)
	get := func(token string) (int, []map[string]any, map[string]any) {
		t.Helper()
		code, obj, _, _ := f.get("/api/v1/orgs/acme/swarm", token)
		var rows []map[string]any
		list, _ := obj["projects"].([]any)
		for _, x := range list {
			rows = append(rows, x.(map[string]any))
		}
		return code, rows, obj
	}

	code, rows, obj := get(ana)
	if code != 200 || len(rows) != 2 || obj["attention"] != float64(1) || obj["others"] != float64(0) {
		t.Fatalf("ana: %d %v", code, obj)
	}
	first, second := rows[0], rows[1]
	if first["project"] != "acme/cerrado" || first["trunk"] != "red" || first["incident"] != float64(3) || first["incident_owner"] != "ana" ||
		first["attention"] != true || first["tokens_today"] != float64(30) || first["tokens_7_days"] != float64(30) {
		t.Errorf("el rojo va primero, con quién lo lleva y su gasto: %v", first)
	}
	if needs := first["needs_person"].(map[string]any); needs["total"] != float64(3) || needs["approvals"] != float64(2) || needs["held_changes"] != float64(1) {
		t.Errorf("lo que espera a una persona: %v", needs)
	}
	if second["project"] != "acme/abierto" || second["trunk"] != "green" || second["green"] != float64(7) || second["attention"] != false {
		t.Errorf("el verde: %v", second)
	}

	// Las tareas por aprobar y las aportaciones retenidas solo se cuentan a quien puede decidirlas: con un token, el que además
	// lleva project.settings; y nunca a quien no mantiene el proyecto.
	needsOf := func(token string) map[string]any {
		t.Helper()
		_, rows, obj := get(token)
		for _, r := range rows {
			if r["project"] == "acme/cerrado" {
				return r["needs_person"].(map[string]any)
			}
		}
		t.Fatalf("sin «cerrado»: %v", obj)
		return nil
	}
	if n := needsOf(ana); n["tasks_to_approve"] != float64(0) || n["held_contributions"] != float64(0) {
		t.Errorf("token sin project.settings: %v", n)
	}
	if n := needsOf(f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)); n["tasks_to_approve"] != float64(4) ||
		n["held_contributions"] != float64(1) || n["total"] != float64(8) {
		t.Errorf("quien mantiene: %v", n)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if n := needsOf(f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectSettings)); n["tasks_to_approve"] != float64(0) ||
		n["held_contributions"] != float64(0) || n["total"] != float64(3) {
		t.Errorf("quien contribuye: %v", n)
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2`, f.priv.ID, f.beto.ID); err != nil {
		t.Fatal(err)
	}

	jh := jhDe(t, f.servidor(t), ana)
	if code, out := jh("organizacion", "enjambre", "acme"); code != 0 || !strings.Contains(out, "acme/cerrado: ROJO, lo lleva ana (incidente 3)") || !strings.Contains(out, "acme/abierto: verde") {
		t.Errorf("jh: %d %s", code, out)
	}

	// beto es de la organización y no tiene acceso a «cerrado»: no aparece ni contado.
	code, rows, obj = get(f.token(t, f.beto, f.beto, authz.ProjectRead))
	if raw, _ := json.Marshal(obj); code != 200 || len(rows) != 1 || rows[0]["project"] != "acme/abierto" || obj["others"] != float64(0) || strings.Contains(string(raw), "cerrado") {
		t.Fatalf("beto: %d %v", code, obj)
	}

	// Quien no es miembro de nada ve que hay un proyecto público y nada de él.
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	code, rows, obj = get(f.token(t, carla, carla, authz.ProjectRead))
	if code != 200 || len(rows) != 0 || obj["others"] != float64(1) || obj["attention"] != float64(0) {
		t.Fatalf("quien no es miembro: %d %v", code, obj)
	}

	// Una lectura vieja no dice nada del tronco.
	if _, err := f.pool.Exec(ctx, `UPDATE project_now SET read_at = read_at - interval '1 hour' WHERE project_id = $1`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	_, rows, _ = get(ana)
	if len(rows) != 2 || rows[1]["trunk"] != "unknown" || rows[1]["green"] != nil {
		t.Errorf("lectura vieja: %v", rows)
	}

	if code, _, _ := get(""); code != 401 {
		t.Errorf("sin credencial: %d", code)
	}
	if code, obj, _, _ := f.get("/api/v1/orgs/nada/swarm", ana); code != 404 {
		t.Errorf("organización que no existe: %d %v", code, errCode(obj))
	}
}

// El informe saca exactamente los proyectos en que Member dice que sí, también con un agente y con un rol suelto.
func TestEnjambreDeUnaOrganizacionSigueAMember(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	az := authz.New(f.q)
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &carla.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	f.botEnCerrado(t, "contributor")
	for _, u := range []store.User{f.ana, f.beto, f.bot, carla} {
		actor := authz.ActorOf(u)
		var want []uuid.UUID
		for _, p := range []store.Project{f.pub, f.priv} {
			if az.Member(ctx, actor, authz.ProjectRes(p)) {
				want = append(want, p.ID)
			}
		}
		rep, err := panorama.Load(ctx, f.pool, az, actor, f.org, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var got []uuid.UUID
		for _, p := range rep.Projects {
			got = append(got, p.ID)
		}
		byID := func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) }
		slices.SortFunc(want, byID)
		slices.SortFunc(got, byID)
		if !slices.Equal(got, want) {
			t.Errorf("%s: el informe saca %v y Member dice %v", u.Handle, got, want)
		}
	}
}
