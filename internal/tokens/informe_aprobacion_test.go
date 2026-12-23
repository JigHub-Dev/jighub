package tokens_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
)

// «Quién puede qué» marca lo que espera aprobación de la organización, y solo eso. Quien no puede el informe no ve nada.
func TestElInformeDeAccesosMarcaLoQueEsperaAprobacion(t *testing.T) {
	a := conAprobacion(t)
	ctx := context.Background()
	a.must(t, a.tok.SetApprovalRequired(ctx, a.caller(a.owner), a.org, true))
	a.policy(t, "de-ana", a.person.ID)
	a.policy(t, "de-olga", a.owner.ID)
	svc := accounts.New(a.pool, a.az)

	rep, err := svc.OrgAccessReport(ctx, a.caller(a.owner), a.org, accounts.ReportFilter{})
	a.must(t, err)
	got := map[string]bool{}
	for _, c := range rep.Credentials {
		got[c.Name] = c.Pending
	}
	if pending, ok := got["de-ana"]; !ok || !pending {
		t.Errorf("la que espera no sale marcada: %+v", rep.Credentials)
	}
	if pending, ok := got["de-olga"]; !ok || pending {
		t.Errorf("la de una dueña no espera: %+v", rep.Credentials)
	}

	_, err = svc.OrgAccessReport(ctx, a.caller(a.person), a.org, accounts.ReportFilter{})
	kind(t, err, accounts.KindForbidden, "quien no administra")
}
