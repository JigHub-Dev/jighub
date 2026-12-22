package audit_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// anotador se porta como el pool: con el contexto cancelado no escribe.
type anotador struct {
	store.Querier
	lineas []store.InsertAuditParams
	org    uuid.UUID
	plazo  bool
}

func (a *anotador) InsertAudit(ctx context.Context, p store.InsertAuditParams) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.org = rls.From(ctx).Org
	_, a.plazo = ctx.Deadline()
	a.lineas = append(a.lineas, p)
	return nil
}

func TestConLaPeticionCortadaLaLineaQuedaIgual(t *testing.T) {
	org := uuid.New()
	ctx, cortar := context.WithCancel(rls.WithOrg(context.Background(), org))
	cortar()
	e := audit.Event{OrgID: &org, Action: audit.ProjectUpdated, ResourceKind: "project", ResourceID: "p"}

	a := &anotador{}
	audit.New(a).Log(ctx, e)
	if len(a.lineas) != 1 || a.org != org || !a.plazo {
		t.Fatalf("Log: %d líneas, organización %v, plazo propio %v", len(a.lineas), a.org, a.plazo)
	}
	if err := audit.Record(ctx, a, e); err != nil || len(a.lineas) != 2 {
		t.Fatalf("Record: %v, %d líneas", err, len(a.lineas))
	}
	// Dentro de una transacción la línea tiene que fallar con el cambio.
	if err := audit.Write(ctx, a, e); err == nil || len(a.lineas) != 2 {
		t.Fatalf("Write no se suelta de la petición: %v, %d líneas", err, len(a.lineas))
	}
}
