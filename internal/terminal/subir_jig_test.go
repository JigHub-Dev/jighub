package terminal

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnLaMismaCarpetaJigGanaAGit(t *testing.T) {
	casa, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(casa, "demo")
	for _, d := range []string{filepath.Join(dir, ".git"), filepath.Join(casa, ".jig")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	p := &peticion{e: &Entorno{Var: func(k string) string {
		if k == "HOME" {
			return casa
		}
		return ""
	}}}
	if hay := p.mirarCarpeta(dir); hay.clase != hayGit {
		t.Fatalf("solo git: %+v", hay)
	}
	escribir(t, filepath.Join(casa, ".jig", "client-sources.json"), []byte(`{"`+filepath.ToSlash(dir)+`":"demo"}`), 0o600)
	if hay := p.mirarCarpeta(dir); hay.clase != hayJig || hay.proyecto != "demo" {
		t.Fatalf("git y jig: %+v", hay)
	}
}
