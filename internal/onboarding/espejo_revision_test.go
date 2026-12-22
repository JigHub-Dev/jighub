package onboarding

import (
	"errors"
	"testing"

	"jighub/internal/jigd"
)

// Un espejo detenido por la revisión exigida lo dice así, no como un permiso que falta.
func TestEspejoDetenidoPorLaRevision(t *testing.T) {
	var f *Failure
	if !errors.As(pushFailure(&jigd.ReviewError{Op: "git_push"}), &f) || f.Code != PauseReview || !f.Permanent || f.Msg != MirrorHeldByReview {
		t.Fatalf("%+v", f)
	}
}
