package proposals_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// B8: el servicio rechaza las rutas que en el disco de quien mantiene serían otra cosa, venga la versión de donde venga.
func TestProposalPaths(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	carmen, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "carmen", DisplayName: "Carmen"})
	for _, u := range []store.User{ana, carmen} { // del equipo: quien es de fuera tiene un tope de intentos más bajo
		_ = q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "maintainer"})
	}

	base := map[string]string{"README.md": "# app\n", "Src/a.go": "package a\n", "sola/x": "x\n", "atajo": "Src",
		"caf\u00e9.md": "caf\u00e9\n", "strasse.md": "s\n", "viejo/Jig.toml": "a = 1\n", "viejo/punto.": "p\n", "dos/a": "a\n"}
	fj := newFake(t)
	fj.symlinks = map[string]bool{"app:atajo": true}
	fj.seed("app", base)
	cs := conv.New(pool, q)
	svc := proposals.New(pool, q, fj, cs, trunks.New(q, noTrunks{}))
	svc.SetAccess(authz.New(q))
	cs.Register(svc.Kind())

	add := func(paths ...string) proposals.Input {
		in := proposals.Input{Title: "rutas"}
		for _, path := range paths {
			in.Files = append(in.Files, proposals.FileInput{Path: path, Content: []byte("nuevo\n")})
		}
		return in
	}
	refused := func(in proposals.Input, want string) {
		t.Helper()
		_, err := svc.Create(ctx, p, ana, in)
		if !proposals.IsUserError(err) || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: se esperaba un rechazo con %q, dio %v", in.Files, want, err)
		}
	}
	refused(add("Jig.toml"), "se confunde con jig.toml")
	refused(add("sub/JIG.TOML"), "se confunde con jig.toml")
	refused(proposals.Input{Title: "parche", Patch: "diff --git a/Jig.toml b/Jig.toml\nnew file mode 100644\n--- /dev/null\n+++ b/Jig.toml\n@@ -0,0 +1 @@\n+[check]\n"}, "se confunde con jig.toml")
	refused(add("readme.md"), "mayúsculas o acentos")
	refused(add("src/b.go"), "mayúsculas o acentos")
	refused(add("atajo/b.go"), "enlace simbólico")
	refused(add("atajo"), "enlace simbólico")
	refused(add("README.md/x"), "es un archivo, no una carpeta")
	refused(add("sola"), "Ya hay una carpeta")
	refused(add("nuevo/A.txt", "nuevo/a.txt"), "mayúsculas o acentos")
	refused(add("Docs/a.txt", "docs/b.txt"), "mayúsculas o acentos")
	refused(add("caf\u00e9.txt", "cafe\u0301.txt"), "aparece dos veces")
	refused(add("stra\u00dfe.md"), "mayúsculas o acentos")
	refused(add("\u017ftrasse.md"), "mayúsculas o acentos")
	refused(add("jig.toml\ufe0f"), "se confunde con jig.toml")
	refused(add("sub/jig\u034f.toml"), "se confunde con jig.toml")
	refused(add("notas."), "punto")
	refused(add("README.md\ufe0f"), "mayúsculas o acentos")
	refused(add("carpeta./x"), "punto")
	refused(add(strings.Repeat("h/", 64)+"x"), "niveles")
	refused(add("c", "c/d"), "de la misma propuesta")
	refused(add("nueva /x"), "espacio")

	accepted := func(in proposals.Input) proposals.Proposal {
		t.Helper()
		// Cada caso usa solo la última: las anteriores se cierran para no llegar al cupo de abiertas.
		if _, err := pool.Exec(ctx, "UPDATE proposals SET state = 'closed', close_reason = 'author' WHERE state = 'open'"); err != nil {
			t.Fatal(err)
		}
		pr, err := svc.Create(ctx, p, ana, in)
		if err != nil {
			t.Fatalf("%+v: %v", in.Files, err)
		}
		return pr
	}
	pr := accepted(add("jig.toml")) // tal cual sí se puede proponer
	if _, err := svc.AddRevision(ctx, p, ana, pr.Number, add("Jig.toml")); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "jig.toml") {
		t.Fatalf("una versión nueva pasa las mismas reglas: %v", err)
	}
	// Cambiar solo las mayúsculas (borrando lo anterior) y poner un archivo donde se vacía una carpeta sí entra.
	accepted(proposals.Input{Title: "renombrar", Files: []proposals.FileInput{{Path: "README.md", Delete: true}, {Path: "Readme.md", Content: []byte("# app\n")}}})
	accepted(proposals.Input{Title: "carpeta a archivo", Files: []proposals.FileInput{{Path: "sola/x", Delete: true}, {Path: "sola", Content: []byte("y\n")}}})

	// Lo que ya está en el proyecto se modifica aunque su nombre hoy no se admitiría, y en NFD se encuentra igual.
	accepted(add("viejo/Jig.toml", "viejo/punto."))
	accepted(add(strings.Repeat("h/", 63) + "x"))
	nfd := accepted(add("cafe\u0301.md"))
	if got, err := svc.Files(ctx, nfd, nfd.Rev); err != nil || len(got) != 1 || got[0].Path != "caf\u00e9.md" || got[0].Op != "modify" {
		t.Fatalf("en NFD: %+v %v", got, err)
	}
	accepted(proposals.Input{Title: "borrar", Files: []proposals.FileInput{{Path: "cafe\u0301.md", Delete: true}}})
	accepted(proposals.Input{Title: "parche NFD", Patch: "diff --git a/cafe\u0301.md b/cafe\u0301.md\n--- a/cafe\u0301.md\n+++ b/cafe\u0301.md\n@@ -1 +1 @@\n-caf\u00e9\n+t\u00e9\n"})

	// Una versión ya guardada en NFD se sigue pudiendo unir, también si borra un archivo para escribirlo con otras mayúsculas.
	saved := accepted(proposals.Input{Title: "guardada en NFD", Files: []proposals.FileInput{{Path: "caf\u00e9.md", Delete: true}, {Path: "Caf\u00e9.md", Content: []byte("caf\u00e9\n")}}})
	for _, path := range []string{"caf\u00e9.md", "Caf\u00e9.md"} {
		if _, err := pool.Exec(ctx, `UPDATE proposal_changes SET path = $1 WHERE path = $2 AND revision_id IN (SELECT id FROM proposal_revisions WHERE proposal_id = $3)`,
			strings.Replace(path, "\u00e9", "e\u0301", 1), path, saved.ID); err != nil {
			t.Fatal(err)
		}
	}
	if checks, err := svc.Checks(ctx, p, saved); err != nil || checks[0].State == "fail" {
		t.Fatalf("guardada en NFD: %+v %v", checks, err)
	}

	// El tope de niveles es para lo nuevo: un archivo que ya está más hondo se modifica.
	deep := strings.Repeat("h/", 70) + "x"
	withDeep := map[string]string{deep: "x\n"}
	for k, v := range base {
		withDeep[k] = v
	}
	fj.seed("app", withDeep)
	accepted(add(deep))
	refused(add(strings.Repeat("h/", 70)+"y"), "niveles")
	fj.seed("app", base)

	// Borrar lo que la punta ya no tiene no vacía la carpeta: lo nuevo que hay en ella sigue ahí.
	stale := accepted(proposals.Input{Title: "carpeta a archivo 2", Files: []proposals.FileInput{{Path: "dos/a", Delete: true}, {Path: "dos", Content: []byte("y\n")}}})
	moved := map[string]string{"dos/b": "b\n"}
	for k, v := range base {
		if k != "dos/a" {
			moved[k] = v
		}
	}
	fj.seed("app", moved)
	if checks, err := svc.Checks(ctx, p, stale); err != nil || checks[0].State != "fail" || !strings.Contains(fmt.Sprintf("%+v", checks[0].Clashes), "Ya hay una carpeta") {
		t.Fatalf("borrado que ya no está: %+v %v", checks, err)
	}
	fj.seed("app", base)

	// La punta convierte en choque una propuesta guardada: ni se une ni se pone al día.
	pr = accepted(add("nota.md"))
	next := map[string]string{"Nota.md": "otra\n"}
	for k, v := range base {
		next[k] = v
	}
	fj.seed("app", next)
	checks, err := svc.Checks(ctx, p, pr)
	if err != nil || checks[0].State != "fail" || len(checks[0].Clashes) != 1 || !strings.Contains(checks[0].Clashes[0].Why, "Nota.md") {
		t.Fatalf("comprobaciones: %+v %v", checks, err)
	}
	var need *proposals.ErrNeedsUpdate
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, pr.Rev); !errors.As(err, &need) {
		t.Fatalf("unir: %v", err)
	}
	if _, err := svc.Rebase(ctx, p, ana, pr.Number, pr.Rev); !errors.As(err, &need) {
		t.Fatalf("poner al día: %v", err)
	}
}
