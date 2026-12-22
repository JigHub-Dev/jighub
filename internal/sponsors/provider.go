package sponsors

import (
	"context"

	"github.com/google/uuid"
)

// PaymentProvider es la costura entre el modelo de patrocinio y quien mueve el dinero. Hoy solo existe TestProvider, que
// registra el compromiso y no mueve nada. El proveedor real (comisiones, verificación de quien cobra, impuestos, devoluciones)
// es una decisión abierta del dueño: docs/DECISIONES.md, «Patrocinio». Mientras no exista, Service rechaza cualquier proveedor
// que no sea simulado, así que no se puede cobrar por error.
type PaymentProvider interface {
	// Name es el nombre que se guarda con cada compromiso.
	Name() string
	// Simulated dice si el proveedor deja el dinero quieto. Service solo usa proveedores simulados.
	Simulated() bool
	// Commit registra el compromiso y devuelve su referencia en el proveedor.
	Commit(ctx context.Context, c Commitment) (Receipt, error)
	// Cancel anula un compromiso ya registrado.
	Cancel(ctx context.Context, ref string) error
}

// Commitment es lo que se le pide al proveedor: sin datos de pago de nadie.
type Commitment struct {
	ID          uuid.UUID
	Sponsor     string // nombre de usuario de quien patrocina
	Target      string // a quién: «@usuario» u «organización»
	AmountMinor int64
	Currency    string
	Period      string
}

// Receipt es la respuesta del proveedor.
type Receipt struct {
	Ref string
}

// TestProvider es el proveedor de pruebas: no habla con nadie ni mueve dinero. Su referencia empieza por «simulado-».
type TestProvider struct{}

func (TestProvider) Name() string    { return "prueba" }
func (TestProvider) Simulated() bool { return true }

func (TestProvider) Commit(_ context.Context, c Commitment) (Receipt, error) {
	return Receipt{Ref: "simulado-" + c.ID.String()}, nil
}

func (TestProvider) Cancel(context.Context, string) error { return nil }
