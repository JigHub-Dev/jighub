package onboarding_test

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/onboarding"
)

// git no llega a la red interna aunque la dirección se haya dado por buena antes: conecta por el proxy de netguard, que mira la
// IP al conectar.
func TestCloneRefusesInternalAddressAtConnect(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1:1/x.git", "https://localhost:1/x.git"} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		err = onboarding.Clone(context.Background(), onboarding.CloneOpts{URL: u, Dir: filepath.Join(t.TempDir(), "r"), AllowHTTP: true})
		var f *onboarding.Failure
		if !errors.As(err, &f) || !f.Permanent || !strings.Contains(f.Msg, "red interna") {
			t.Errorf("%s: %v", raw, err)
		}
	}
}
