package onboarding_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"jighub/internal/onboarding"
)

// Un clon que se pasa del tope y acaba antes de la primera medida del vigilante tampoco se queda.
func TestClonRapidoQueSePasaNoSeQueda(t *testing.T) {
	m := newMirrorEnv(t)
	gs := serveGit(t, m.linearRepo(), "")
	u, err := url.Parse(gs.URL + "/demo.git")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "r")
	err = onboarding.Clone(context.Background(), onboarding.CloneOpts{URL: u, Dir: dir, AllowHTTP: true, AllowPrivate: true, MaxBytes: 1})
	var f *onboarding.Failure
	if !errors.As(err, &f) || f.Code != onboarding.CodeTooBig {
		t.Fatalf("quería «demasiado grande»: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("el clon sigue en el disco: %v", err)
	}
}
