package jigd_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// runnerAuth firma como el runner de jighub que sea: registra la máquina con la clave del cliente y le da el token que jighub le daría.
type runnerAuth struct {
	t           *testing.T
	q           *store.Queries
	exch        *tokens.Exchanger
	owner       store.User
	org         store.Organization
	public      string
	runner      *store.Runner
	lastSubject *string
}

func (a runnerAuth) Token(ctx context.Context, r jigd.TokenRequest) (string, time.Time, error) {
	if a.runner.ID == uuid.Nil {
		runner, err := a.q.CreateRunner(ctx, store.CreateRunnerParams{OrgID: a.org.ID, OwnerUserID: a.owner.ID, Name: "mini de pruebas", Jkt: r.JKT, PublicJwk: []byte("{}")})
		if err != nil {
			return "", time.Time{}, err
		}
		*a.runner = runner
	}
	tok, c, err := a.exch.RunnerToken(ctx, *a.runner, "jig-runner", a.public, []string{"project:e2e:run"})
	if err != nil {
		a.t.Log(err)
		return "", time.Time{}, err
	}
	*a.lastSubject = c.Sub
	return tok, time.Unix(c.Exp, 0), nil
}

// D102 contra un jigd real que sabe `project_group`: el token que jighub da a una máquina y lo que jighub le dice a jig del proyecto
// se reconocen; sin decirlo, o si la máquina es de otra organización, no hay trabajo para ella.
func TestRealRunnerDeSuOrganizacion(t *testing.T) {
	const issuer = "https://jighub.e2e.test"
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := tokens.NewKeyring(ctx, q, func() []byte { b := make([]byte, 32); _, _ = rand.Read(b); return b }())
	if err != nil {
		t.Fatal(err)
	}
	jd, public, cert := netJigd(t, keys)
	var ping struct{ Capabilities []string }
	if err := json.Unmarshal(jd.Call("ping", nil), &ping); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ping.Capabilities, jigd.CapProjectGroup) {
		t.Skip("este jigd no anuncia project_group")
	}
	jd.Create("e2e", map[string]string{"a.txt": "a\n"})
	t.Cleanup(jigd.ReadForTest("runner_claim"))

	org := func(slug string) store.Organization {
		o, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	mine, other := org("equipo"), org("otra")
	exch := tokens.NewExchanger(nil, keys, authz.New(q), q, issuer, []string{public})
	client := func(auth jigd.Auth) *jigd.Client {
		c, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: auth})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	runner := func(o store.Organization) (func() []string, *string) {
		sub := new(string)
		c := client(runnerAuth{t: t, q: q, exch: exch, owner: ana, org: o, public: public, runner: &store.Runner{}, lastSubject: sub})
		return func() []string {
			var out struct{ Projects []string }
			if err := c.Call(ctx, "runner_claim", map[string]any{"labels": []string{}}, &out); err != nil {
				t.Fatalf("runner_claim: %v", err)
			}
			return out.Projects
		}, sub
	}
	claimMine, sub := runner(mine)
	claimOther, _ := runner(other)

	if got := claimMine(); slices.Contains(got, "e2e") {
		t.Fatalf("sin organización el runner ya sirve el proyecto: %v", got)
	}
	service := client(scopedAuth{keys: keys, aud: public, ana: ana, grant: func(asked string) string { return asked }})
	if ok, err := service.SupportsProjectGroup(ctx); err != nil || !ok {
		t.Fatalf("capacidad por red: %v %v", ok, err)
	}
	if err := service.SetProjectGroup(ctx, "e2e", tokens.JigGroup(issuer, "org:"+mine.ID.String())); err != nil {
		t.Fatal(err)
	}
	if got := claimMine(); !slices.Contains(got, "e2e") {
		t.Errorf("el runner de la organización del proyecto (%s) no lo sirve: %v", *sub, got)
	}
	if got := claimOther(); slices.Contains(got, "e2e") {
		t.Errorf("el runner de otra organización sirve el proyecto: %v", got)
	}
}
