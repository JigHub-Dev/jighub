package accounts_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/oauthsrv"
	"jighub/internal/secret"
	"jighub/internal/store"
)

// Expulsar mientras la aplicación refresca: el refresco tiene su token bloqueado y la expulsión, la autorización; al emitir el
// par nuevo el refresco pide la autorización (clave ajena). Ninguno de los dos puede morir por abrazo mortal.
func TestSacarMientrasSeRefresca(t *testing.T) {
	d := newDosOrgs(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	grant, _ := d.oauth(t, "oat", []store.Organization{d.org}, nil)
	refresh := secret.Hash(oauthsrv.PrefixRefresh + "ort")
	_, err := d.q.CreateOAuthToken(ctx, store.CreateOAuthTokenParams{GrantID: grant, Kind: "refresh", TokenHash: refresh, Scopes: []string{"project.read"},
		ExpiresAt: d.expires})
	must(err)

	refreshing, err := d.pool.Begin(ctx)
	must(err)
	defer func() { _ = refreshing.Rollback(context.Background()) }()
	rq := store.New(refreshing)
	row, err := rq.GetOAuthRefreshForUpdate(ctx, refresh)
	must(err)
	must(rq.UseOAuthRefresh(ctx, row.TokenID))

	cutting, err := d.pool.Begin(ctx)
	must(err)
	defer func() { _ = cutting.Rollback(context.Background()) }()
	cq := store.New(cutting)
	var cutter, refresher int32
	must(cutting.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&cutter))
	must(refreshing.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&refresher))
	done := make(chan error, 1)
	go func() {
		cut, err := cq.CortarAutorizacionesEnOrg(ctx, store.CortarAutorizacionesEnOrgParams{Reason: "expulsión", UserID: d.v.ID, OrgID: d.org.ID,
			Ids: []uuid.UUID{d.v.ID}})
		if err == nil {
			grants := []uuid.UUID{}
			for _, g := range cut {
				grants = append(grants, g.ID)
			}
			err = cq.CortarTokensDeAutorizaciones(ctx, grants)
		}
		if err == nil {
			err = cutting.Commit(ctx)
		}
		done <- err
	}()
	for blocked := false; !blocked; {
		select {
		case err := <-done:
			t.Fatalf("la expulsión no esperó al refresco: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
		must(d.pool.QueryRow(ctx, "SELECT $2::int = ANY(pg_blocking_pids($1::int))", cutter, refresher).Scan(&blocked))
	}

	_, err = rq.CreateOAuthToken(ctx, store.CreateOAuthTokenParams{GrantID: grant, Kind: "access", TokenHash: secret.Hash("el-nuevo"), Scopes: []string{"project.read"},
		ExpiresAt: d.expires})
	if err != nil {
		t.Errorf("el refresco: %v", err)
	} else {
		must(refreshing.Commit(ctx))
	}
	_ = refreshing.Rollback(context.Background()) // si falló, suelta lo suyo
	if err := <-done; err != nil {
		t.Errorf("la expulsión: %v", err)
	}
	g, err := d.q.GetOAuthGrant(ctx, grant)
	must(err)
	if !g.RevokedAt.Valid {
		t.Error("la autorización sigue viva")
	}
}
