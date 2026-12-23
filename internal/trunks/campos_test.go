package trunks_test

import (
	"testing"

	"jighub/internal/campoerr"
	"jighub/internal/trunks"
)

// El «no» a un origen o a un patrón dice su campo y sigue siendo el mismo error.
func TestElNoDeUnTroncoDiceElCampo(t *testing.T) {
	_, err := trunks.ParseOrigin("v1")
	if d, ok := campoerr.De(err); !ok || d.Field != "origin" {
		t.Errorf("origen: %+v %v", d, ok)
	}
	_, err = trunks.ParsePatterns([]string{"v?"})
	if d, ok := campoerr.De(err); !ok || d.Field != "patterns" || !trunks.IsUserError(err) {
		t.Errorf("patrones: %+v %v %v", d, ok, err)
	}
}
