package issues_test

import (
	"context"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// `is:aceptado` deja solo los que quien mantiene aceptó, en la lista y en la cuenta, y sobrevive a la forma canónica.
func TestFiltroAceptados(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	for _, title := range []string{"uno", "dos"} {
		if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.SetAccepted(ctx, e.cp, 2, ana, true); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.List(ctx, e.cp, issues.ParseQuery("is:open is:accepted"))
	if err != nil || res.Total != 1 || res.Open != 1 || len(res.Items) != 1 || res.Items[0].Number != 2 {
		t.Fatalf("aceptados: %+v %v", res, err)
	}
	if got := issues.ParseQuery("is:open is:aceptados").String(); got != "is:open is:aceptado" {
		t.Fatalf("canónica: %q", got)
	}
}
