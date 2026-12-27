// Package tapado es la puerta por la que el motivo y la tarea de `jig land` salen de jighub: lo que parezca una clave va como
// «[clave tapada: tipo]», nunca con parte del valor. Lo que se manda (webhooks, chats, push, correo, bandeja, feeds, actividad,
// notas de versión) se tapa siempre; lo que se pide (web, API, MCP, jh), solo a quien no es miembro. Aquí no se detecta nada: el
// detector lo pone internal/claves al cargarse.
package tapado

import (
	"context"

	"github.com/google/uuid"
)

var (
	detector = func(s string) string { return s }
	puesto   bool
)

// Registrar pone el detector. Solo lo llama internal/claves, al cargarse.
func Registrar(f func(string) string) {
	detector, puesto = f, true
	olvidar()
}

// Puesto dice si hay detector: un programa que no enlazara internal/claves no taparía nada.
func Puesto() bool { return puesto }

// Texto es s con cada clave marcada.
func Texto(s string) string {
	if s == "" {
		return s
	}
	return revisar(s)
}

type claveSistema struct{}

// ComoSistema marca ctx como trabajo que calcula o guarda para todos: no se tapa; se tapa al enseñarlo.
func ComoSistema(ctx context.Context) context.Context {
	return context.WithValue(ctx, claveSistema{}, true)
}

// EsSistema dice si ctx pidió leer sin tapar.
func EsSistema(ctx context.Context) bool {
	v, _ := ctx.Value(claveSistema{}).(bool)
	return v
}

type claveFuera struct{}

// ConFuera deja en ctx cómo saber si quien lee no es miembro de un proyecto de jighub (internal/tapado/ajeno).
func ConFuera(ctx context.Context, fuera func(context.Context, uuid.UUID) bool) context.Context {
	return context.WithValue(ctx, claveFuera{}, fuera)
}

func deFuera(ctx context.Context, project uuid.UUID) bool {
	if EsSistema(ctx) { // lo que se calcula o se guarda es de todos; se tapa al enseñarlo
		return false
	}
	f, _ := ctx.Value(claveFuera{}).(func(context.Context, uuid.UUID) bool)
	return f != nil && f(ctx, project)
}

// Para es s para quien lee en ctx: tapado solo si no es miembro del proyecto. Sin nada que tapar no se pregunta quién es.
func Para(ctx context.Context, project uuid.UUID, s string) string {
	if t := Texto(s); t != s && deFuera(ctx, project) {
		return t
	}
	return s
}
