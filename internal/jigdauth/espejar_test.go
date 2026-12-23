package jigdauth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

const pushScope = "project:mio:admin all:admin"

// Nadie consigue que jighub firme un `git_push` sin un espejo suyo activo y corriendo: ni otra cuenta, ni con otra carpeta u otro
// proyecto, ni con el espejo pausado, ni después de que quien lo activó deje de administrar el proyecto.
func TestAttackElTokenDeEmpujarSoloConSuEspejo(t *testing.T) {
	e := newIssuerEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e.iss.ImportDir = t.TempDir()
	id := uuid.New()
	_, err := e.q.CreateMirror(ctx, store.CreateMirrorParams{ID: id, OrgID: e.mio.OrgID, ProjectID: e.mio.ID, Url: "https://git.example/x.git",
		Branch: "main", IntervalSecs: 900, CreatedBy: &e.mara.ID})
	must(err)
	good := func() jigd.TokenRequest {
		return jigd.TokenRequest{Scope: pushScope, GitPush: &jigd.GitPushAsk{Mirror: id, Gitdir: jigd.MirrorRepoDir(e.iss.ImportDir, id)}}
	}
	mara := as(authz.ActorOf(e.mara))
	refused := func(name string, ctx context.Context, r jigd.TokenRequest) {
		t.Helper()
		if c, err := e.ask(t, ctx, r); err == nil {
			t.Errorf("%s: se firmó %+v", name, c)
		}
	}
	claim := func() {
		t.Helper()
		_, err := e.q.ClaimMirror(ctx, id)
		must(err)
	}

	refused("sin una corrida en marcha", mara, good())
	claim()

	tok, exp, err := e.iss.Token(mara, good())
	must(err)
	var got struct {
		Sub, Scope, Human string
		Iat, Exp          int64
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(tok, ".")[1])
	must(err)
	must(json.Unmarshal(raw, &got))
	if got.Sub != ServiceHandle || got.Human != "" || got.Scope != pushScope || got.Exp-got.Iat != int64(FolderTTL.Seconds()) || exp.Unix() != got.Exp {
		t.Errorf("token de empujar: %+v", got)
	}

	with := func(f func(r *jigd.TokenRequest)) jigd.TokenRequest {
		r := good()
		f(&r)
		return r
	}
	for name, r := range map[string]jigd.TokenRequest{
		"todo":                  with(func(r *jigd.TokenRequest) { r.Scope = "all:*" }),
		"el alcance suelto":     with(func(r *jigd.TokenRequest) { r.Scope = "all:admin" }),
		"otro proyecto":         with(func(r *jigd.TokenRequest) { r.Scope = "project:ajeno:admin all:admin" }),
		"una carpeta del disco": with(func(r *jigd.TokenRequest) { r.GitPush.Gitdir = "/etc" }),
		"el clon de otro espejo": with(func(r *jigd.TokenRequest) {
			r.GitPush.Gitdir = jigd.MirrorRepoDir(e.iss.ImportDir, uuid.New())
		}),
		"una carpeta que sale": with(func(r *jigd.TokenRequest) { r.GitPush.Gitdir += string(filepath.Separator) + ".." }),
		"un espejo que no hay": with(func(r *jigd.TokenRequest) {
			n := uuid.New()
			r.GitPush = &jigd.GitPushAsk{Mirror: n, Gitdir: jigd.MirrorRepoDir(e.iss.ImportDir, n)}
		}),
		"sin decir qué espejo":    with(func(r *jigd.TokenRequest) { r.GitPush.Mirror = uuid.Nil }),
		"a nombre de una persona": with(func(r *jigd.TokenRequest) { r.Handle = "mara" }),
		"declarando un autor":     with(func(r *jigd.TokenRequest) { r.ActAs = "ana" }),
		"para cerrar otro tronco": with(func(r *jigd.TokenRequest) { r.Retired = "p1" }),
		"como si fuera retirarse": with(func(r *jigd.TokenRequest) { r.Withdraw = true }),
	} {
		refused(name, mara, r)
	}
	refused("la petición de otra cuenta", as(authz.ActorOf(e.ana)), good())
	refused("sin petición", ctx, good())
	refused("una tarea de jighub", authz.AsSystem(ctx), good())

	_, err = e.q.PauseMirror(ctx, store.PauseMirrorParams{ID: id, PauseReason: "manual"})
	must(err)
	refused("espejo pausado", mara, good())
	_, err = e.q.ResumeMirror(ctx, store.ResumeMirrorParams{ID: id, CreatedBy: &e.mara.ID})
	must(err)
	claim()
	if _, err := e.ask(t, mara, good()); err != nil {
		t.Fatalf("reanudado: %v", err)
	}
	must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.mio.OrgID, ProjectID: e.mio.ID, UserID: &e.mara.ID, Role: "contributor"}))
	refused("ya no administra el proyecto", mara, good())
}
