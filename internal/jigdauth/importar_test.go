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
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

const importScope = "project:traido:create project:traido:admin all:admin"

// Nadie consigue que jighub firme `all:admin` sin una importación suya en marcha: ni otra cuenta, ni con otra carpeta u otro
// proyecto, ni pidiendo el alcance suelto, ni después de perder el permiso.
func TestAttackElTokenDeImportarSoloConSuImportacion(t *testing.T) {
	e := newIssuerEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	org := e.mio.OrgID
	role := func(u store.User, r string) {
		must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org, UserID: u.ID, Role: r}))
	}
	role(e.mara, "maintainer")
	role(e.beto, "maintainer") // puede crear proyectos, pero la importación no es suya
	e.iss.ImportDir = t.TempDir()

	id := uuid.New()
	create := func(name string) {
		t.Helper()
		_, err := e.q.CreateImport(ctx, store.CreateImportParams{ID: id, OrgID: org, RequestedBy: &e.mara.ID, SourceUrl: "https://git.example/x.git",
			History: true, Slug: name, Name: name, Visibility: authz.VisPrivate, JigdProject: name})
		must(err)
	}
	create("traido")
	good := func() jigd.TokenRequest {
		return jigd.TokenRequest{Scope: importScope, GitImport: &jigd.GitImportAsk{ID: id, Repo: jigd.ImportRepoDir(e.iss.ImportDir, id)}}
	}
	state := func(s string) {
		t.Helper()
		_, err := e.q.SetImportState(ctx, store.SetImportStateParams{ID: id, State: s})
		must(err)
	}
	mara := as(authz.ActorOf(e.mara))
	refused := func(name string, ctx context.Context, r jigd.TokenRequest) {
		t.Helper()
		if c, err := e.ask(t, ctx, r); err == nil {
			t.Errorf("%s: se firmó %+v", name, c)
		}
	}

	state(onboarding.StImporting)
	refused("sin haber apuntado que se va a pedir a jig", mara, good())
	_, err := e.q.NoteImportWrite(ctx, store.NoteImportWriteParams{ImportID: id, OrgID: org, JigdProject: "traido"})
	must(err)
	state(onboarding.StCloning)
	refused("antes de importar", mara, good())
	state(onboarding.StImporting)

	tok, exp, err := e.iss.Token(mara, good())
	must(err)
	var got struct {
		Sub, Scope, Human string
		Iat, Exp          int64
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(tok, ".")[1])
	must(err)
	must(json.Unmarshal(raw, &got))
	if got.Sub != ServiceHandle || got.Human != "" || got.Scope != importScope || got.Exp-got.Iat != int64(ImportTTL.Seconds()) || exp.Unix() != got.Exp {
		t.Errorf("token de importar: %+v", got)
	}

	with := func(f func(r *jigd.TokenRequest)) jigd.TokenRequest {
		r := good()
		f(&r)
		return r
	}
	for name, r := range map[string]jigd.TokenRequest{
		"sin ser un git_import":    {Scope: importScope},
		"el alcance suelto":        {Scope: "all:admin"},
		"sin permisos de proyecto": with(func(r *jigd.TokenRequest) { r.Scope = "all:admin" }),
		"otro proyecto":            with(func(r *jigd.TokenRequest) { r.Scope = strings.ReplaceAll(importScope, "traido", "mio") }),
		"todo":                     with(func(r *jigd.TokenRequest) { r.Scope = "all:*" }),
		"una carpeta del disco":    with(func(r *jigd.TokenRequest) { r.GitImport.Repo = "/etc" }),
		"otra importación":         with(func(r *jigd.TokenRequest) { r.GitImport.Repo = jigd.ImportRepoDir(e.iss.ImportDir, uuid.New()) }),
		"una carpeta que sale":     with(func(r *jigd.TokenRequest) { r.GitImport.Repo += string(filepath.Separator) + ".." }),
		"una dirección":            with(func(r *jigd.TokenRequest) { r.GitImport.Repo = "https://git.example/x.git" }),
		"una importación que no hay": with(func(r *jigd.TokenRequest) {
			n := uuid.New()
			r.GitImport = &jigd.GitImportAsk{ID: n, Repo: jigd.ImportRepoDir(e.iss.ImportDir, n)}
		}),
		"sin decir qué importación": with(func(r *jigd.TokenRequest) { r.GitImport.ID = uuid.Nil }),
		"a nombre de una persona":   with(func(r *jigd.TokenRequest) { r.Handle = "mara" }),
		"declarando un autor":       with(func(r *jigd.TokenRequest) { r.ActAs = "ana" }),
	} {
		refused(name, mara, r)
	}
	refused("la petición de otra cuenta", as(authz.ActorOf(e.beto)), good())
	refused("sin petición ni tarea de jighub", ctx, good())

	// Deshacer lo que dejó una importación que acabó mal es una tarea de jighub: se firma mientras quien la pidió siga pudiendo.
	state(onboarding.StFailed)
	if _, err := e.ask(t, authz.AsSystem(ctx), good()); err != nil {
		t.Errorf("la tarea que comprueba qué escribió una importación: %v", err)
	}
	role(e.mara, "contributor")
	refused("ya no puede crear proyectos", authz.AsSystem(ctx), good())
	refused("ya no puede crear proyectos, con su petición", mara, good())
	role(e.mara, "maintainer")

	// Una que terminó bien ya no pide nada a jig.
	id = uuid.New()
	create("registrado")
	state(onboarding.StImporting)
	_, err = e.q.NoteImportWrite(ctx, store.NoteImportWriteParams{ImportID: id, OrgID: org, JigdProject: "registrado"})
	must(err)
	done := with(func(r *jigd.TokenRequest) { r.Scope = strings.ReplaceAll(importScope, "traido", "registrado") })
	if _, err := e.ask(t, mara, done); err != nil {
		t.Fatalf("importando: %v", err)
	}
	state(onboarding.StDone)
	refused("importación terminada", mara, done)
}
