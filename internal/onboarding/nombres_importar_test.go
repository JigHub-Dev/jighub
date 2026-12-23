package onboarding_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
)

// Un repositorio con dos nombres que jig juntaría no crea nada, dice cuáles son y, al reanudar, se vuelve a bajar: corregido en el
// origen, entra.
func TestImportarConNombresQueChocan(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	root, _ := os.MkdirTemp("", "jhg")
	t.Cleanup(func() { os.RemoveAll(root) })
	bare := filepath.Join(root, "nombres.git")
	git(t, root, nil, "init", "-q", "--bare", "-b", "main", bare)
	ident := []string{"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b"}
	empty := filepath.Join(root, "vacio")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	blob := git(t, bare, nil, "hash-object", "-w", empty)
	// update-index guarda los nombres tal cual sin escribirlos en el disco, que en el Mac juntaría NFC y NFD.
	commit := func(names ...string) {
		index := []string{"GIT_INDEX_FILE=" + filepath.Join(root, "indice")}
		git(t, bare, index, "read-tree", "--empty")
		for _, n := range names {
			git(t, bare, index, "-c", "core.precomposeunicode=false", "update-index", "--add", "--cacheinfo", "100644,"+blob+","+n)
		}
		tree := git(t, bare, index, "write-tree")
		git(t, bare, nil, "update-ref", "refs/heads/main", git(t, bare, ident, "commit-tree", tree, "-m", "c"))
	}
	commit("\u00e9.txt", "e\u0301.txt")
	gs := serveGit(t, root, "")

	imp, err := e.svc.StartImport(ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/nombres.git", Visibility: authz.VisPrivate, History: true})
	if err != nil {
		t.Fatal(err)
	}
	e.drain()
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, false); err != nil {
		t.Fatal(err)
	}
	got := e.importState(imp.ID)
	if got.State != onboarding.StFailed || got.ErrorCode != onboarding.CodeNames || !strings.Contains(got.Error, "«[U+00E9].txt»") || !strings.Contains(got.Error, "«e[U+0301].txt»") {
		t.Fatalf("era un fallo que nombra los dos: %s %s %q", got.State, got.ErrorCode, got.Error)
	}
	if _, err := e.jd.client.ProjectInfo(ctx, imp.JigdProject); !jigd.IsMissing(err) {
		t.Errorf("jig no debía tener el proyecto: %v", err)
	}
	if taken, err := e.q.ProjectNameTaken(ctx, imp.Slug); err != nil || taken {
		t.Errorf("quedó registrado: %v %v", taken, err)
	}
	if onboarding.CloneDone(jigd.ImportRepoDir(e.svc.WorkDir, imp.ID)) {
		t.Error("el clon se conservó: reanudar miraría otra vez el mismo")
	}

	commit("\u00e9.txt", "otro.txt") // sin padre: la historia reescrita
	if _, err := e.svc.Resume(ctx, e.caller(e.owner), imp.ID, ""); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := e.importState(imp.ID); got.State != onboarding.StDone {
		t.Errorf("corregido en el origen: %s %q", got.State, got.Error)
	}
}
