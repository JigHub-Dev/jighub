package proposals_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
)

// «Unir cuando pase» desde una aplicación conectada: se une solo mientras su autorización siga viva y llegue a lo mismo.

var appScopes = []string{"project.land", "project.read"}

// appAsk autoriza una aplicación en la cuenta de diego y deja pedida con ella la unión de la versión 1; devuelve la autorización.
func (e *autoEnv) appAsk() uuid.UUID {
	e.t.Helper()
	must := func(err error) {
		e.t.Helper()
		if err != nil {
			e.t.Fatal(err)
		}
	}
	apps := oauthsrv.New(e.pool, authz.New(e.queries()), "https://hub.example.com")
	e.svc.SetAutoMergeApp(apps.LiveScope)
	app, err := e.q.CreateOAuthApp(e.ctx, store.CreateOAuthAppParams{ClientID: "prueba-unir", Name: "Bot", OwnerUserID: &e.diego.ID,
		RedirectUris: []string{"https://app.example.com/cb"}, Scopes: appScopes, CreatedBy: &e.diego.ID})
	must(err)
	grant, err := e.q.CreateOAuthGrant(e.ctx, store.CreateOAuthGrantParams{AppID: app.ID, UserID: e.diego.ID, Scopes: appScopes,
		Resource: apps.APIResource()})
	must(err)
	var access uuid.UUID
	for kind, life := range map[string]time.Duration{"access": time.Hour, "refresh": 30 * 24 * time.Hour} {
		tok, err := e.q.CreateOAuthToken(e.ctx, store.CreateOAuthTokenParams{GrantID: grant.ID, Kind: kind, TokenHash: []byte("hash-" + kind),
			Scopes: appScopes, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(life), Valid: true}})
		must(err)
		if kind == "access" {
			access = tok.ID
		}
	}
	sc, live, err := apps.LiveScope(e.ctx, e.diego.ID, grant.ID, appScopes)
	must(err)
	if !live {
		e.t.Fatal("la autorización recién creada debe valer")
	}
	sc.ID = access // como la petición: el alcance, con el id de su token de acceso
	must(e.ask(e.diego, 1, authz.ActorOf(e.diego).WithToken(sc)))
	return grant.ID
}

func (e *autoEnv) sql(query string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, query, args...); err != nil {
		e.t.Fatal(err)
	}
}

func TestUnirCuandoPaseDeUnaAplicacion(t *testing.T) {
	e := newAutoEnv(t)
	grant := e.appAsk()
	// El token de acceso caduca en una hora: vale mientras la autorización se pueda renovar.
	e.sql(`UPDATE oauth_tokens SET expires_at = now() - interval '1 minute' WHERE grant_id = $1 AND kind = 'access'`, grant)
	e.green(2)
	e.mustRun()
	if pr := e.now(); e.asked() || len(e.tj.grafts) != 1 {
		t.Fatalf("con la autorización viva se une: %s, %d injertos", pr.State, len(e.tj.grafts))
	}
}

func TestUnirCuandoPaseDeUnaAplicacionQueYaNoVale(t *testing.T) {
	for name, lose := range map[string]func(*autoEnv, uuid.UUID){
		"autorización revocada": func(e *autoEnv, g uuid.UUID) { e.sql(`UPDATE oauth_grants SET revoked_at = now() WHERE id = $1`, g) },
		"autorización caducada": func(e *autoEnv, g uuid.UUID) {
			e.sql(`UPDATE oauth_tokens SET expires_at = now() - interval '1 minute' WHERE grant_id = $1`, g)
		},
		"la aplicación pierde un permiso": func(e *autoEnv, _ uuid.UUID) { e.sql(`UPDATE oauth_apps SET scopes = '{project.read}'`) },
		"la autorización se recorta a un proyecto": func(e *autoEnv, g uuid.UUID) {
			e.sql(`UPDATE oauth_grants SET project_ids = ARRAY[$2::uuid] WHERE id = $1`, g, e.p.ID)
		},
		"la persona pierde el permiso": func(e *autoEnv, _ uuid.UUID) { setRole(e.t, e.queries(), e.p, e.diego, "reader") },
		"sin quien la compruebe":       func(e *autoEnv, _ uuid.UUID) { e.svc.SetAutoMergeApp(nil) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newAutoEnv(t)
			grant := e.appAsk()
			lose(e, grant)
			e.green(2)
			e.mustRun()
			e.unmerged(name)
		})
	}
}
