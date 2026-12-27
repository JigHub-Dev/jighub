package ui

import (
	"context"

	"github.com/google/uuid"
)

// Responsable es quién responde por un agente: su usuario (o el slug de la organización) sin «@» y a dónde lleva. Nombre
// vacío es «no se sabe o quien mira no puede verlo»; Href vacío, que se nombra sin enlace (perfil oculto).
type Responsable struct{ Nombre, Href string }

type responsablesKey struct{}

// ConResponsables deja en el contexto cómo se averigua el responsable de un agente: por su nombre o, si lo que se pinta lo firmó
// una cuenta, por ella. Lo pone quien sirve la página, que es quien sabe quién mira.
func ConResponsables(ctx context.Context, de func(agente string, cuenta *uuid.UUID) Responsable) context.Context {
	return context.WithValue(ctx, responsablesKey{}, de)
}

type adelantoKey struct{}

// ConAdelanto deja en el contexto cómo se averiguan de una vez los responsables de varios agentes (AdelantarResponsables).
func ConAdelanto(ctx context.Context, adelanta func(agentes []string)) context.Context {
	return context.WithValue(ctx, adelantoKey{}, adelanta)
}

// AdelantarResponsables lee juntos los responsables de los agentes que se van a pintar en una lista, para no ir a la base una
// vez por cada uno.
func AdelantarResponsables(ctx context.Context, agentes []string) {
	if adelanta, ok := ctx.Value(adelantoKey{}).(func([]string)); ok && len(agentes) > 1 {
		adelanta(agentes)
	}
}

// ResponsableDe es el responsable del agente para quien mira.
func ResponsableDe(ctx context.Context, agente string) Responsable {
	return ResponsableDeCuenta(ctx, agente, nil)
}

// ResponsableDeCuenta es ResponsableDe de algo firmado por la cuenta `cuenta`; nil si solo se sabe el nombre.
func ResponsableDeCuenta(ctx context.Context, agente string, cuenta *uuid.UUID) Responsable {
	if de, ok := ctx.Value(responsablesKey{}).(func(string, *uuid.UUID) Responsable); ok {
		return de(agente, cuenta)
	}
	return Responsable{}
}
