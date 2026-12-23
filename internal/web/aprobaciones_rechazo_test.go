package web

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// El refresco en vivo vaciaba el motivo del rechazo a medio escribir: el formulario va marcado para que morph.js no lo funda.
func TestRejectFormSurvivesLiveRefresh(t *testing.T) {
	vm := vrevision.ApprovalsVM{Page: vbase.Page{Proj: &vbase.ProjectRef{}, Status: &vbase.Status{}}, CanApprove: true,
		Pending: []vrevision.ApprovalRow{{Approval: jigd.Approval{ID: "A7", State: "pending"}}}}
	var buf bytes.Buffer
	if err := vrevision.ApprovalsLive(vm).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `class="rechazo" data-visto="A7"`) {
		t.Fatalf("el formulario del rechazo no va marcado:\n%s", buf.String())
	}
}
