package vbase

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Lo que se le dice a quien entró y no ve lo que esperaba. Solo habla de su propia cuenta: nunca de si algo ajeno existe.

// cuentasEntrarEnEspanol sirve a las formas sin idioma, que usan las pantallas que todavía no pasan el de la petición.
var cuentasEntrarEnEspanol = idioma.Con(context.Background(), string(idioma.ES))

// OtherAccount es la salida para quien entró con la cuenta que no era.
var OtherAccount = OtherAccountIn(cuentasEntrarEnEspanol)

// OtherAccountIn es OtherAccount en el idioma de ctx.
func OtherAccountIn(ctx context.Context) string { return textos.CuentasEntrarOtraCuenta.T(ctx) }

// SignedInAs dice con qué cuenta se entró y cómo cambiar.
func SignedInAs(handle string) string { return SignedInAsIn(cuentasEntrarEnEspanol, handle) }

// SignedInAsIn es SignedInAs en el idioma de ctx.
func SignedInAsIn(ctx context.Context, handle string) string {
	return textos.CuentasEntrarEntraste.T(ctx, handle) + " " + OtherAccountIn(ctx)
}

// NoOrgTitle y NoOrgHint son de quien no está en ninguna organización y no puede crear una.
func NoOrgTitle(handle string) string { return NoOrgTitleIn(cuentasEntrarEnEspanol, handle) }

// NoOrgTitleIn es NoOrgTitle en el idioma de ctx.
func NoOrgTitleIn(ctx context.Context, handle string) string {
	return textos.CuentasEntrarSinOrgTitulo.T(ctx, handle)
}

var NoOrgHint = NoOrgHintIn(cuentasEntrarEnEspanol)

// NoOrgHintIn es NoOrgHint en el idioma de ctx.
func NoOrgHintIn(ctx context.Context) string {
	return textos.CuentasEntrarSinOrgPista.T(ctx) + " " + OtherAccountIn(ctx)
}

// NoPlaceToCreate es el texto de quien no es mantenedor en ninguna organización. Solo se ofrece crear una a quien puede.
func NoPlaceToCreate(handle string, canCreateOrg bool) string {
	return NoPlaceToCreateIn(cuentasEntrarEnEspanol, handle, canCreateOrg)
}

// NoPlaceToCreateIn es NoPlaceToCreate en el idioma de ctx.
func NoPlaceToCreateIn(ctx context.Context, handle string, canCreateOrg bool) string {
	lead := textos.CuentasEntrarSinSitio.T(ctx) + " "
	if canCreateOrg {
		return lead + textos.CuentasEntrarSinSitioCrea.T(ctx)
	}
	return lead + textos.CuentasEntrarSinSitioPide.T(ctx) + " " + SignedInAsIn(ctx, handle)
}
