package mcpsrv

import (
	"net/http"
	"testing"
)

func TestProponerMandaLaMarcaDelTexto(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"number":2,"title":"t"}`, &seen)
	_, err := s.proposeChange(ctx, proposeInput{Project: "a/b", Proposal: 2, Body: "x", Mark: "v1"})
	if want := `PATCH /api/v1/projects/a/b/proposals/2 {"body":"x","text_version":"v1"}`; err != nil || seen != want {
		t.Errorf("%v %q", err, seen)
	}
}

func TestCambiarVersionMandaLaMarcaDelTexto(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"tag":"v1"}`, &seen)
	notes := "n"
	_, err := s.updateRelease(ctx, releaseUpdateInput{Project: "a/b", Tag: "v1", Notes: &notes, Mark: "v1"})
	if want := `PATCH /api/v1/projects/a/b/releases/v1 {"notes":"n","text_version":"v1"}`; err != nil || seen != want {
		t.Errorf("%v %q", err, seen)
	}
}
