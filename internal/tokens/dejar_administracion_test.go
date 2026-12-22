package tokens_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Ataque: quien administra la instalación se guarda secretos de cuentas ajenas (un token del agente personal de otra, el de
// rotarle el suyo, una sesión de máquina aprobada en nombre de su agente) y los usa después de dejar el cargo.
func TestDejarLaAdministracionNoDejaTokensAjenos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	admin := func(on bool) {
		t.Helper()
		must(e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: e.other.ID, IsInstanceAdmin: on}))
	}
	create := func(by, owner store.User) (string, store.ApiToken) {
		t.Helper()
		raw, tok, err := e.tok.Create(ctx, e.caller(by), tokens.CreateInput{Owner: owner, Name: "t-" + uuid.NewString()[:8], Permissions: []authz.Action{authz.ProjectRead}})
		must(err)
		return raw, tok
	}
	admin(true)
	beto, err := e.q.GetUser(ctx, e.other.ID)
	must(err)

	ofAgent, _ := create(beto, e.agent)
	_, hers := create(e.person, e.person)
	rotated, _, err := e.tok.Rotate(ctx, e.caller(beto), hers.ID, 0)
	must(err)
	ownerKeeps, _ := create(e.person, e.agent)
	betoKeeps, _ := create(beto, beto)

	app, err := e.q.GetOAuthAppByClientID(ctx, "jig")
	must(err)
	grant, err := e.q.CreateMachineGrant(ctx, store.CreateMachineGrantParams{AppID: app.ID, UserID: e.agent.ID, Scopes: []string{"project.read"},
		Jkt: "clave", ApprovedBy: &beto.ID, Machine: "portátil"})
	must(err)

	admin(false)
	admin(true) // devolverle el cargo no resucita nada
	for name, raw := range map[string]string{"el del agente de otra": ofAgent, "el que sacó rotando el de otra": rotated} {
		if _, err := e.tok.Authenticate(ctx, raw, "203.0.113.9"); err == nil {
			t.Errorf("%s sigue vivo", name)
		}
	}
	for name, raw := range map[string]string{"el que la dueña emitió para su agente": ownerKeeps, "el suyo": betoKeeps} {
		if _, err := e.tok.Authenticate(ctx, raw, "203.0.113.9"); err != nil {
			t.Errorf("%s no debía caer: %v", name, err)
		}
	}
	if g, err := e.q.GetOAuthGrant(ctx, grant.ID); err != nil || !g.RevokedAt.Valid {
		t.Errorf("la sesión de máquina aprobada en nombre del agente de otra sigue viva (%v)", err)
	}

	// Lo que ya estaba así antes de la regla: la misma función que corre la migración.
	admin(false)
	old := "jh_agt_de_antes"
	_, err = e.q.CreateToken(ctx, store.CreateTokenParams{UserID: e.agent.ID, Name: old, Prefix: "jh_agt_x", TokenHash: secret.Hash(old),
		Permissions: []string{"project.read"}, CreatedBy: &beto.ID, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
	must(err)
	_, err = e.pool.Exec(ctx, "SELECT jighub_revocar_emitidos_para_otros($1)", beto.ID)
	must(err)
	if _, err := e.tok.Authenticate(ctx, old, "203.0.113.9"); err == nil {
		t.Error("el que quedó de antes sigue vivo")
	}
	if _, err := e.tok.Authenticate(ctx, ownerKeeps, "203.0.113.9"); err != nil {
		t.Errorf("la limpieza se llevó el de la dueña: %v", err)
	}
}
