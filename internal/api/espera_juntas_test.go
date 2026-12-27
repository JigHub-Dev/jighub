package api_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/proposals"
	"jighub/internal/recuerdo"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// waitingJoinsReads comprueba que, con las lecturas juntas (db.Joined, como en el servidor), la espera contesta lo mismo que
// pidiéndolas de una en una, byte por byte y con los mismos permisos, y en bastantes menos idas a la base.
func waitingJoinsReads(t *testing.T, f *fixture, tools api.Tools, credentials ...string) {
	t.Helper()
	pool, seen := dbtest.Contado(t, f.pool)
	q := recuerdo.Queries{Queries: store.New(db.Joined{Pool: pool})}
	az := authz.New(q)
	cs := conv.New(pool, q)
	l := labels.New(q, cs)
	props := proposals.New(pool, q, &apiJig{}, cs, nil)
	cs.Register(props.Kind())
	props.SetAccess(az)
	a := api.New(api.Deps{Q: q, Authz: az, Tokens: tokens.New(pool, az), BaseURL: "https://hub.example.com", DB: pool, SecretKey: testSecretKey})
	a.SetIssues(api.IssueTools{Issues: issues.New(pool, q, cs, l), Conv: cs, Labels: l})
	a.SetTools(tools)
	a.SetProposals(api.ProposalTools{Props: props})

	get := func(h http.Handler, token string) (int, string) {
		req := httptest.NewRequest("GET", "/api/v1/user/waiting", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	// Como el servidor: cada petición recuerda lo que ya preguntó.
	remembering := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { a.ServeHTTP(w, r.WithContext(db.Remember(r.Context()))) })
	for _, token := range credentials {
		code, want := get(f.h, token)
		get(remembering, token) // lo que la primera petición de una ficha escribe no cuenta
		seen.Tomar("")
		gotCode, got := get(remembering, token)
		trips := seen.Idas()
		queries := len(seen.Tomar(""))
		if gotCode != code || got != want {
			t.Errorf("juntas contesta otra cosa: %d %s\nen vez de %d %s", gotCode, got, code, want)
		}
		if code == http.StatusOK && len(got) > 200 && trips*3 > queries*2 {
			t.Errorf("espera: %d idas para %d consultas", trips, queries)
		}
	}
}
