package tokens_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

func (a *aprobacion) emite(t *testing.T, by, owner store.User, projects ...uuid.UUID) store.ApiToken {
	t.Helper()
	_, tok, err := a.tok.Create(context.Background(), a.caller(by), tokens.CreateInput{Owner: owner, Name: "r-" + uuid.NewString()[:8],
		Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: projects})
	a.must(t, err)
	return tok
}

func (a *aprobacion) rota(t *testing.T, by store.User, id uuid.UUID) store.ApiToken {
	t.Helper()
	_, tok, err := a.tok.Rotate(context.Background(), a.caller(by), id, time.Hour)
	a.must(t, err)
	return tok
}

func (a *aprobacion) rotaElMismo(t *testing.T, u store.User, id uuid.UUID) store.ApiToken {
	t.Helper()
	_, tok, err := a.tok.RotateOwn(context.Background(), accounts.Caller{Actor: a.actor(u, id), IP: "203.0.113.5"})
	a.must(t, err)
	return tok
}

func TestRotarHeredaLoQueYaEntraba(t *testing.T) {
	a := conAprobacion(t)
	ctx := context.Background()
	old := a.emite(t, a.person, a.person)
	a.must(t, a.tok.SetApprovalRequired(ctx, a.caller(a.owner), a.org, true))

	// Cadena de rotaciones de las dos clases: lo de antes de exigirlo sigue entrando.
	one := a.rota(t, a.person, old.ID)
	two := a.rota(t, a.person, one.ID)
	three := a.rotaElMismo(t, a.person, two.ID)
	four := a.rota(t, a.person, three.ID)
	for i, tok := range []store.ApiToken{one, three, four} {
		if !a.enters(a.person, tok.ID, a.priv) || !a.enters(a.person, tok.ID, a.theirs) {
			t.Fatalf("rotado %d: lo heredado sigue entrando, aquí y en la otra organización", i)
		}
	}

	// Lo aprobado, también.
	fresh := a.emite(t, a.person, a.person)
	a.must(t, a.tok.ApproveOrgAccess(ctx, a.caller(a.owner), a.org, fresh.ID))
	next := a.rotaElMismo(t, a.person, a.rota(t, a.person, fresh.ID).ID)
	if !a.enters(a.person, next.ID, a.priv) {
		t.Fatal("la aprobación pasa por la cadena")
	}

	// Heredar es del rotado, no de la cuenta: un token nuevo espera.
	if a.enters(a.person, a.emite(t, a.person, a.person).ID, a.priv) {
		t.Fatal("un token nuevo no hereda nada")
	}

	// Quien dice venir de otro pidiendo más permisos no hereda.
	wider, err := a.q.CreateToken(ctx, store.CreateTokenParams{UserID: a.person.ID, Name: "de-mas", Prefix: "jhp_demas", TokenHash: []byte("de-mas"),
		Permissions: []string{"project.read", "project.land"}, CreatedBy: &a.person.ID, ExpiresAt: four.ExpiresAt, RotatedFrom: &four.ID})
	a.must(t, err)
	if a.enters(a.person, wider.ID, a.priv) {
		t.Fatal("con más permisos es otra emisión")
	}

	// El recorte sigue a la cadena.
	a.must(t, a.tok.CutOrgAccess(ctx, a.caller(a.owner), a.org, four.ID))
	cut := a.rotaElMismo(t, a.person, four.ID)
	if a.enters(a.person, cut.ID, a.priv) || !a.enters(a.person, cut.ID, a.theirs) {
		t.Fatal("rotar no salta el recorte ni toca la otra organización")
	}
}

func TestRotarNoApruebaLoQueEsperaba(t *testing.T) {
	a := conAprobacion(t)
	ctx := context.Background()
	zoe, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: "zoe", DisplayName: "zoe"})
	a.must(t, err)
	a.must(t, a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: zoe.ID, Role: "owner"}))
	a.must(t, a.tok.SetApprovalRequired(ctx, a.caller(a.owner), a.org, true))

	waiting := a.emite(t, a.person, a.person)
	one := a.rota(t, a.person, waiting.ID)
	two := a.rotaElMismo(t, a.person, a.rota(t, a.person, one.ID).ID)
	for _, tok := range []store.ApiToken{one, two} {
		if a.enters(a.person, tok.ID, a.priv) || !a.enters(a.person, tok.ID, a.theirs) {
			t.Fatal("lo que esperaba sigue esperando al rotar, y solo aquí")
		}
	}

	// Que lo rote una dueña no lo aprueba: zoe lo emitió, dejó de serlo y olga lo rota. Pasa a mantenedora: bajando más, sus
	// tokens para agentes de la organización se revocan (jighub_bajar_de_rol).
	byZoe := a.emite(t, zoe, a.casa, a.priv.ID)
	a.must(t, a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: zoe.ID, Role: "maintainer"}))
	byOlga := a.rota(t, a.owner, byZoe.ID)
	if a.enters(a.casa, byZoe.ID, a.priv) || a.enters(a.casa, byOlga.ID, a.priv) {
		t.Fatal("rotar no es aprobar")
	}

	// Aprobar el rotado lo deja entrar, a él y a los que salgan de él.
	a.must(t, a.tok.ApproveOrgAccess(ctx, a.caller(a.owner), a.org, byOlga.ID))
	if !a.enters(a.casa, a.rota(t, a.owner, byOlga.ID).ID, a.priv) {
		t.Fatal("aprobado entra")
	}
}

// Lo emitido antes de que la otra organización lo exigiera sigue entrando allí al rotar, haya o no esperado en la primera.
func TestRotarEnDosOrganizacionesQueExigenAprobacion(t *testing.T) {
	a := conAprobacion(t)
	ctx := context.Background()
	old := a.emite(t, a.person, a.person)
	a.must(t, a.tok.SetApprovalRequired(ctx, a.caller(a.owner), a.org, true))
	between := a.emite(t, a.person, a.person)
	a.must(t, a.tok.SetApprovalRequired(ctx, a.caller(a.other2(t)), a.otra, true))
	after := a.emite(t, a.person, a.person)

	for _, x := range []struct {
		what        string
		id          uuid.UUID
		here, there bool
	}{
		{"anterior a las dos", old.ID, true, true},
		{"entre las dos", between.ID, false, true},
		{"posterior a las dos", after.ID, false, false},
	} {
		tok := a.rota(t, a.person, x.id)
		if a.enters(a.person, tok.ID, a.priv) != x.here || a.enters(a.person, tok.ID, a.theirs) != x.there {
			t.Fatalf("%s: aquí %v, allí %v", x.what, a.enters(a.person, tok.ID, a.priv), a.enters(a.person, tok.ID, a.theirs))
		}
	}
}

// Renovar una sesión de jh o de jig no abre otra: el token de acceso nuevo responde por la misma.
func TestRenovarUnaSesionConservaSuAprobacion(t *testing.T) {
	a := conAprobacion(t)
	ctx := context.Background()
	before, _ := a.grant(t, "jighub-terminal", a.person.ID, &a.person.ID, "antes", nil)
	a.must(t, a.tok.SetApprovalRequired(ctx, a.caller(a.owner), a.org, true))
	after, _ := a.grant(t, "jighub-terminal", a.person.ID, &a.person.ID, "despues", nil)
	renew := func(grant uuid.UUID) (access uuid.UUID) {
		t.Helper()
		a.n++
		a.must(t, a.pool.QueryRow(ctx, `INSERT INTO oauth_tokens (grant_id, kind, token_hash, scopes, expires_at)
			VALUES ($1, 'access', $2, '{project.read}', now() + interval '1 hour') RETURNING id`, grant, []byte{a.n}).Scan(&access))
		return access
	}
	if !a.enters(a.person, renew(before), a.priv) || a.enters(a.person, renew(after), a.priv) {
		t.Fatal("renovar no cambia lo que la sesión tenía")
	}
}
