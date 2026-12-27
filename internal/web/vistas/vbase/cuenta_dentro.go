package vbase

import (
	"context"

	"jighub/internal/textos"
)

// Lo que se le dice a quien entró y no ve lo que esperaba. Solo habla de su propia cuenta: nunca de si algo ajeno existe.

// OtherAccountIn es la salida para quien entró con la cuenta que no era.
func OtherAccountIn(ctx context.Context) string { return textos.CuentasEntrarOtraCuenta.T(ctx) }

// SignedInAsIn dice con qué cuenta se entró y cómo cambiar.
func SignedInAsIn(ctx context.Context, handle string) string {
	return textos.CuentasEntrarEntraste.T(ctx, handle) + " " + OtherAccountIn(ctx)
}

// NoOrgTitleIn y NoOrgHintIn son de quien no está en ninguna organización y no puede crear una.
func NoOrgTitleIn(ctx context.Context, handle string) string {
	return textos.CuentasEntrarSinOrgTitulo.T(ctx, handle)
}

func NoOrgHintIn(ctx context.Context) string {
	can := textos.CuentasEntrarSinOrgPuedes.T(ctx) + " " + textos.CuentasEntrarSinOrgCrear.T(ctx)
	if CodeClosed(ctx) { // ni proponer ni derivar: no se ofrece
		can = textos.CuentasEntrarSinOrgCerr.T(ctx)
	}
	return can + " " + textos.CuentasEntrarSinOrgPista.T(ctx) + " " + OtherAccountIn(ctx)
}

// NoPlaceToCreateIn es el texto de quien no es mantenedor en ninguna organización. Solo se ofrece crear una a quien puede.
func NoPlaceToCreateIn(ctx context.Context, handle string, canCreateOrg bool) string {
	lead := textos.CuentasEntrarSinSitio.T(ctx) + " "
	if canCreateOrg {
		return lead + textos.CuentasEntrarSinSitioCrea.T(ctx)
	}
	return lead + textos.CuentasEntrarSinSitioPide.T(ctx) + " " + SignedInAsIn(ctx, handle)
}
