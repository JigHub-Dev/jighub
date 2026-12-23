package onboarding

import (
	"errors"
	"net/url"
	"testing"

	"jighub/internal/jigd"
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
