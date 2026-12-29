package onboarding

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
)

func TestClassifyPushStopsWhenTheDestinationDiverged(t *testing.T) {
	u := &url.URL{Scheme: "https", Host: "github.com"}
	for out, want := range map[string]string{
		"!\tabc:refs/heads/main\t[rejected] (fetch first)":                                            PushDiverged,
		"!\tabc:refs/heads/main\t[rejected] (non-fast-forward)":                                       PushDiverged,
		"!\tabc:refs/heads/main\t[remote rejected] (protected branch hook declined)":                  PushRefused,
		"remote: Permission to a/b.git denied to x.\nfatal: The requested URL returned error: 403":    CodeAuth,
		"ERROR: The key you are authenticating with has been marked as read only.":                    CodeAuth,
		"fatal: repository 'https://github.com/a/b.git/' not found\nreturned error: 404 en el camino": CodeNotFound,
	} {
		if f := classifyPush(out, u); f.Code != want || !f.Permanent {
			t.Errorf("%q: %s (permanente %v)", out, f.Code, f.Permanent)
		}
	}
	if f := classifyPush("fatal: unable to access: Could not resolve host: github.com", u); f.Permanent {
		t.Error("un fallo de red se reintenta")
	}
}

func TestBundleRefusalsPauseTheMirror(t *testing.T) {
	for reason, want := range map[string]string{"private_paths": PushPrivate, "private_content": PushContent, "": PausePermission} {
		err := bundleFailure(&jigd.Error{Op: "git_bundle", Code: "Forbidden", Details: []byte(`{"reason":"` + reason + `"}`)}, 1<<20)
		var f *Failure
		if !errors.As(err, &f) || f.Code != want || !f.Permanent {
			t.Errorf("%q: %v", reason, err)
		}
	}
	var f *Failure
	if !errors.As(bundleFailure(jigd.ErrBundleTooLarge, 1<<20), &f) || f.Code != CodeTooBig {
		t.Error("pasado el tope se para")
	}
}

// Lo que se arregla solo se reintenta, y lo que no, se para diciendo cuál de las dos cosas pasó.
func TestClassifyPushSaysWhatTheDestinationDid(t *testing.T) {
	u := &url.URL{Scheme: "https", Host: "gitlab.example"}
	const rejected = "\n!\tabc:refs/heads/main\t[remote rejected] "
	for _, c := range []struct {
		out, code string
		permanent bool
		say       idioma.Texto
	}{
		{"remote: GitLab: You are not allowed to push code to protected branches on this project." + rejected + "(pre-receive hook declined)", PushRefused, true, textos.EntregaBEnvioRechazado},
		{"remote: error: GH001: Large files detected." + rejected + "(pre-receive hook declined)", PushRefused, true, textos.EntregaBEnvioDestinoGrande},
		{"error: RPC failed; HTTP 413 curl 22 The requested URL returned error: 413\nfatal: the remote end hung up unexpectedly", PushRefused, true, textos.EntregaBEnvioDestinoGrande},
		{"remote: fatal: write error: No space left on device" + rejected + "(unpacker error)", CodeGit, false, textos.EntregaBEnvioDestinoNoGuardo},
		{"fatal: write error: No space left on device\nfatal: early EOF", CodeGit, false, textos.EntregaBEnvioDiscoServidor},
		{rejected + "(failed to lock)", CodeGit, false, textos.EntregaBEnvioDestinoOcupado},
		{"remote: error: cannot lock ref 'refs/heads/main': 'refs/heads/main/x' exists; cannot create it" + rejected + "(failed to update ref)", PushRefused, true, textos.EntregaBEnvioRechazado},
		{rejected + "(non-fast-forward)", PushDiverged, true, textos.EntregaBEnvioDivergio},
		{"fatal: mismatched algorithms: client sha1; server sha256", PushRefused, true, textos.EntregaBEnvioDestinoSHA256},
		{"fatal: the receiving end does not support this repository's hash algorithm\nfatal: the remote end hung up unexpectedly", PushRefused, true, textos.EntregaBEnvioDestinoSHA256},
	} {
		if f := classifyPush(c.out, u); f.Code != c.code || f.Permanent != c.permanent || f.Msg != c.say.En(idioma.ES) {
			t.Errorf("%q: %s (permanente %v): %s", c.out, f.Code, f.Permanent, f.Msg)
		}
	}
	if msg := blockedFailure().Msg; !strings.Contains(msg, "JIGHUB_WEBHOOKS_ALLOW_PRIVATE") {
		t.Errorf("nombra otro ajuste: %s", msg)
	}
}
