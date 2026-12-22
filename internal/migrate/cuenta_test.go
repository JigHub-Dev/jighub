package migrate_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// fixedSpace dice que al dueño le queda free; el resto no lo usa una tanda.
type fixedSpace struct {
	onboarding.Space
	free int64
}

func (f fixedSpace) Free(context.Context, uuid.UUID) (int64, bool, error) { return f.free, true, nil }

func ghRepo(name, visibility string, private bool, kib int) map[string]any {
	return map[string]any{"full_name": "acme/" + name, "private": private, "visibility": visibility, "size": kib}
}

func accountEnv(t *testing.T, repos ...map[string]any) *env {
	e := newEnv(t)
	e.gh.account = repos
	e.svc.EnqueueAccount = func(context.Context, pgx.Tx, uuid.UUID) error { return nil }
	return e
}

func (e *env) list(u store.User, token string) store.AccountImport {
	e.t.Helper()
	b, err := e.svc.ListAccount(e.ctx, e.caller(u), migrate.AccountRequest{Provider: "github", Account: "github.com/acme", Token: token, Org: e.org})
	if err != nil {
		e.t.Fatalf("ListAccount: %v", err)
	}
	return b
}

func (e *env) items(b store.AccountImport) map[string]store.AccountImportRepo {
	e.t.Helper()
	rows, err := e.q.ListAccountImportRepos(e.ctx, b.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]store.AccountImportRepo{}
	for _, r := range rows {
		out[r.Path] = r
	}
	return out
}

func (e *env) choice(b store.AccountImport, visibility string, paths ...string) migrate.AccountChoice {
	in := migrate.AccountChoice{Visibility: visibility, Pieces: []string{migrate.PieceLabels}}
	items := e.items(b)
	for _, p := range paths {
		in.Selected = append(in.Selected, items[p].ID)
	}
	return in
}

func (e *env) startAccount(u store.User, b store.AccountImport, in migrate.AccountChoice) {
	e.t.Helper()
	if _, err := e.svc.StartAccount(e.ctx, e.caller(u), b.ID, in); err != nil {
		e.t.Fatalf("StartAccount: %v", err)
	}
}

func (e *env) advance(b store.AccountImport) time.Duration {
	e.t.Helper()
	wait, err := e.svc.RunAccount(rls.WithOrg(e.ctx, e.org.ID), b.ID, false)
	if err != nil {
		e.t.Fatalf("RunAccount: %v", err)
	}
	return wait
}

func (e *env) batch(id uuid.UUID) store.AccountImport {
	e.t.Helper()
	b, err := e.q.GetAccountImport(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return b
}

// finishChild da por terminada la migración en marcha de un repositorio de la tanda.
func (e *env) finishChild(b store.AccountImport, path string) {
	e.t.Helper()
	it := e.items(b)[path]
	if it.MigrationID == nil {
		e.t.Fatalf("%s no tiene migración: %s %s", path, it.State, it.Error)
	}
	if _, err := e.q.FinishMigration(e.ctx, store.FinishMigrationParams{ID: *it.MigrationID, State: migrate.StDone}); err != nil {
		e.t.Fatal(err)
	}
}

func TestAccountListIsPrivateToWhoAsked(t *testing.T) {
	e := accountEnv(t, ghRepo("app", "public", false, 10), ghRepo("secreto", "private", true, 20), ghRepo("raro", "", false, 0),
		map[string]any{"full_name": "otra/ajeno", "private": false, "visibility": "public"})
	b := e.list(e.admin, "ghp_secretisimo")
	items := e.items(b)
	if len(items) != 3 {
		t.Fatalf("repositorios: %v", items)
	}
	for path, want := range map[string]string{"acme/app": "public", "acme/secreto": "private", "acme/raro": "private"} {
		if got := items[path].Visibility; got != want {
			t.Errorf("%s: visibilidad %q, se esperaba %q", path, got, want)
		}
	}
	if s := items["acme/secreto"].SizeBytes; s == nil || *s != 20*1024 {
		t.Errorf("tamaño: %v", s)
	}
	if bytes.Contains(e.batch(b.ID).TokenSealed, []byte("ghp_secretisimo")) {
		t.Error("el token quedó sin cifrar")
	}
	for _, p := range e.gh.requested() {
		if strings.Contains(p, "ghp_secretisimo") {
			t.Error("el token viajó en la dirección: " + p)
		}
	}
	_, err := e.svc.Account(e.ctx, e.caller(e.lector), b.ID)
	wantKind(t, err, accounts.KindNotFound)
	wantKind(t, e.svc.CancelAccount(e.ctx, e.caller(e.lector), b.ID), accounts.KindNotFound)
	_, err = e.svc.ListAccount(e.ctx, e.caller(e.lector), migrate.AccountRequest{Provider: "github", Account: "acme", Org: e.org})
	wantKind(t, err, accounts.KindForbidden)
}

func TestAccountVisibilityNeverRises(t *testing.T) {
	e := accountEnv(t, ghRepo("abierto", "public", false, 1), ghRepo("cerrado", "public", false, 1), ghRepo("secreto", "private", true, 1))
	b := e.list(e.admin, "")
	// Se cierra en el origen después de listar.
	e.gh.mu.Lock()
	e.gh.account[1] = ghRepo("cerrado", "private", true, 1)
	e.gh.mu.Unlock()
	e.startAccount(e.admin, b, e.choice(b, authz.VisPublic, "acme/abierto", "acme/cerrado", "acme/secreto"))
	for _, p := range []string{"acme/abierto", "acme/cerrado", "acme/secreto"} {
		e.advance(b)
		e.finishChild(b, p)
	}
	e.advance(b)
	var got []string
	for _, in := range e.code.started {
		got = append(got, in.Name+"="+in.Visibility)
	}
	if strings.Join(got, " ") != "abierto=public cerrado=private secreto=private" {
		t.Errorf("visibilidades: %v", got)
	}
	if done := e.batch(b.ID); done.State != migrate.BatchDone || done.TokenSealed != nil {
		t.Errorf("tanda: %s %q", done.State, done.Detail)
	}
}

func TestAccountCeilingIsPrivate(t *testing.T) {
	e := accountEnv(t, ghRepo("abierto", "public", false, 1))
	b := e.list(e.admin, "")
	e.startAccount(e.admin, b, e.choice(b, authz.VisPrivate, "acme/abierto"))
	e.advance(b)
	if len(e.code.started) != 1 || e.code.started[0].Visibility != authz.VisPrivate {
		t.Errorf("pedidos: %+v", e.code.started)
	}
}

func TestAccountDoesNotStartWithoutRoom(t *testing.T) {
	e := accountEnv(t, ghRepo("grande", "private", true, 2048))
	e.svc.Space = fixedSpace{free: 1 << 20}
	b := e.list(e.admin, "")
	_, err := e.svc.StartAccount(e.ctx, e.caller(e.admin), b.ID, e.choice(b, authz.VisPrivate, "acme/grande"))
	wantKind(t, err, accounts.KindConflict)
	if e.batch(b.ID).State != migrate.BatchDraft || len(e.code.started) != 0 {
		t.Error("empezó sin caber")
	}
}

func TestAccountOneFailureDoesNotStopTheRest(t *testing.T) {
	e := accountEnv(t, ghRepo("fantasma", "private", true, 1), ghRepo("otro", "private", true, 1))
	b := e.list(e.admin, "")
	e.gh.mu.Lock()
	e.gh.account = e.gh.account[1:] // el primero desaparece del origen
	e.gh.mu.Unlock()
	e.startAccount(e.admin, b, e.choice(b, authz.VisPrivate, "acme/fantasma", "acme/otro"))
	if wait := e.advance(b); wait <= 0 {
		t.Fatal("se esperaba la migración del segundo en marcha")
	}
	items := e.items(b)
	if items["acme/fantasma"].State != migrate.ItemFailed || items["acme/fantasma"].Error == "" || items["acme/otro"].State != migrate.ItemRunning {
		t.Fatalf("estados: %+v", items)
	}
	e.finishChild(b, "acme/otro")
	if e.advance(b) != 0 || e.batch(b.ID).State != migrate.BatchDone {
		t.Error("la tanda no terminó")
	}
	// Se reanuda solo lo que falló.
	if err := e.svc.ResumeAccount(e.ctx, e.caller(e.admin), b.ID, ""); err != nil {
		t.Fatal(err)
	}
	items = e.items(b)
	if items["acme/fantasma"].State != migrate.ItemPending || items["acme/otro"].State != migrate.ItemDone {
		t.Errorf("tras reanudar: %+v", items)
	}
}

func TestAccountCancel(t *testing.T) {
	e := accountEnv(t, ghRepo("uno", "private", true, 1), ghRepo("dos", "private", true, 1))
	b := e.list(e.admin, "ghp_x")
	e.startAccount(e.admin, b, e.choice(b, authz.VisPrivate, "acme/uno", "acme/dos"))
	e.advance(b)
	if err := e.svc.CancelAccount(e.ctx, e.caller(e.admin), b.ID); err != nil {
		t.Fatal(err)
	}
	items := e.items(b)
	if items["acme/uno"].State != migrate.ItemCanceled || items["acme/dos"].State != migrate.ItemCanceled {
		t.Errorf("estados: %+v", items)
	}
	if m := e.get(*items["acme/uno"].MigrationID); m.State != migrate.StCanceled {
		t.Errorf("la migración en marcha quedó %s", m.State)
	}
	if done := e.batch(b.ID); done.State != migrate.BatchCanceled || done.TokenSealed != nil {
		t.Errorf("tanda: %s", done.State)
	}
	if e.advance(b) != 0 || len(e.code.started) != 1 {
		t.Error("siguió después de cancelar")
	}
}

func TestAccountPermissionIsRecheckedBetweenRepos(t *testing.T) {
	e := accountEnv(t, ghRepo("uno", "private", true, 1), ghRepo("dos", "private", true, 1))
	u, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "maite", DisplayName: "maite"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertOrgMember(e.ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: u.ID, Role: string(authz.RoleOwner)}); err != nil {
		t.Fatal(err)
	}
	b := e.list(u, "")
	e.startAccount(u, b, e.choice(b, authz.VisPrivate, "acme/uno", "acme/dos"))
	e.advance(b)
	e.finishChild(b, "acme/uno")
	if _, err := e.q.RemoveOrgMember(e.ctx, store.RemoveOrgMemberParams{OrgID: e.org.ID, UserID: u.ID}); err != nil {
		t.Fatal(err)
	}
	e.advance(b)
	items := e.items(b)
	if len(e.code.started) != 1 || e.batch(b.ID).State != migrate.BatchDone || items["acme/uno"].State != migrate.ItemDone || items["acme/dos"].State != migrate.ItemFailed {
		t.Errorf("sin permiso siguió: %d, %+v", len(e.code.started), e.items(b))
	}
}

func TestAccountDoesNotGoOnWithoutItsToken(t *testing.T) {
	e := accountEnv(t, ghRepo("uno", "private", true, 1))
	b := e.list(e.admin, "ghp_x")
	e.startAccount(e.admin, b, e.choice(b, authz.VisPrivate, "acme/uno"))
	e.svc.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	e.advance(b)
	if len(e.code.started) != 0 || e.items(b)["acme/uno"].State != migrate.ItemFailed {
		t.Errorf("siguió sin token: %+v", e.items(b))
	}
	wantKind(t, e.svc.ResumeAccount(e.ctx, e.caller(e.admin), b.ID, ""), accounts.KindInvalid)
}
