package accounts

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// En la nube el acceso de empresas (SSO y SCIM de una organización) todavía no está abierto: solo lo configura y lo usa la
// administración de la instalación. Una conexión o un token que puso otra persona no sirve para entrar, dar de alta ni enlazar.
// En la instalación de una empresa (EnterpriseAdminOnly apagado) no cambia nada.

// ReasonEnterpriseClosed marca el rechazo, para quien tenga que distinguirlo.
const ReasonEnterpriseClosed = "empresas-cerrado"

// EnterpriseClosed es el rechazo que ve quien no puede. contact es el contacto público ya configurado (vacío si no hay).
func EnterpriseClosed(contact string) *Error {
	msg := "El acceso de empresas todavía no está abierto"
	if contact != "" { // sin contacto configurado no se invita a escribir a ninguna parte
		msg += ". Escríbenos: " + contact
	}
	return &Error{Kind: KindForbidden, Reason: ReasonEnterpriseClosed, Msg: msg + "."}
}

// ByAdmin dice si la cuenta es de una persona que administra la instalación y sigue activa. nil no lo es.
func ByAdmin(ctx context.Context, q store.Querier, id *uuid.UUID) (bool, error) {
	if id == nil {
		return false, nil
	}
	u, err := q.GetUser(ctx, *id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && u.IsInstanceAdmin && !u.DisabledAt.Valid, err
}

// enterprise frena a quien quiere configurar o mirar el SSO o el SCIM de una organización sin poder. Va después de s.must.
func (s *Service) enterprise(c Caller) error {
	if s.EnterpriseAdminOnly && !c.Actor.Admin {
		return EnterpriseClosed(s.Contact)
	}
	return nil
}

// adminMade frena seguir usando una conexión que no puso la administración: sus identidades ya ligadas vinieron de ese proveedor,
// así que no se adopta, se crea otra.
func (s *Service) adminMade(ctx context.Context, q store.Querier, by *uuid.UUID) error {
	if !s.EnterpriseAdminOnly {
		return nil
	}
	ok, err := ByAdmin(ctx, q, by)
	if err == nil && !ok {
		return invalid("Esta conexión la puso un dueño de la organización antes de que el acceso de empresas pasara a la administración: bórrala y crea otra.")
	}
	return err
}
