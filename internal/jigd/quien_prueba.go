package jigd

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/rls"
)

// NadiePrueba es lo que se dice, en toda la web, con PruebasNadie.
const NadiePrueba = "Nadie prueba los cambios de este proyecto todavía." // idioma: no (la web usa textos)

// SinRunner es lo que se dice cuando la verificación está encendida y no hay ningún runner: aquí conectar uno sí lo arregla.
const SinRunner = "Sin probar, no hay ningún runner conectado." // idioma: no (la web usa textos)

// QueEsVerde explica el verde a quien llega de nuevo.
const QueEsVerde = "«Verde» es el último cambio del tronco que pasó las pruebas." // idioma: no (la web usa textos)

// SinMaquinas sustituye a SinRunner donde desde esta instalación todavía no se puede conectar ninguna máquina.
const SinMaquinas = "Sin probar: aquí todavía no se pueden conectar máquinas de pruebas. " + QueEsVerde // idioma: no (la web usa textos)

// SinVerificacion es lo que se dice de un cambio cuando el proyecto no tiene la verificación encendida.
const SinVerificacion = "Sin probar: el proyecto no tiene la verificación encendida en su jig.toml." // idioma: no (la web usa textos)

// ProbaraAlConectar es lo que se dice con PruebasAlConectar. No promete cuándo.
const ProbaraAlConectar = "Se probará cuando se conecte la máquina que prueba este proyecto." // idioma: no (la web usa textos)

// Pruebas dice quién va a probar lo que entra en un proyecto. La web solo promete «el servidor la prueba y, si falla, la
// revierte» con PruebasSolas.
type Pruebas int

const (
	// PruebasNoSeSabe: el estado no se pudo leer. Ni se promete, ni se afirma que nadie prueba, ni se da nada por cerrado.
	PruebasNoSeSabe Pruebas = iota
	// PruebasSolas: la verificación está encendida, hay quien la corra ahora y corre sin que nadie la pida.
	PruebasSolas
	// PruebasAMano: hay quien la corra, pero solo cuando alguien lo pide.
	PruebasAMano
	// PruebasAlConectar: ahora no hay ninguna máquina conectada, pero una asignada dio señales en los últimos 7 días. Lo que
	// entra queda sin probar hasta que vuelva: se sigue esperando el verde.
	PruebasAlConectar
	// PruebasNadie: la verificación está apagada, o ninguna máquina conectada ni asignada y vista en 7 días puede probar.
	PruebasNadie
)

// Maquinas sabe qué máquinas asignadas a un proyecto se vieron hace poco (lo guarda jighub; runners.Testers lo cumple).
type Maquinas interface {
	ProjectHasRecentRunner(ctx context.Context, project uuid.UUID) (bool, error)
}

// QuienPrueba lo decide a partir de la respuesta de VerifyStatus, que se le pasa tal cual con su error, y del registro de
// máquinas de jighub, que solo consulta si ahora mismo no hay quien pruebe. project es el id del proyecto en jighub.
//
// `can_run` de jigd cubre el ejecutor del propio servidor y las máquinas conectadas en este momento. Un jigd que no lo manda es
// anterior a las máquinas y prueba él mismo, salvo que diga en `untested` que nadie lo hace.
func QuienPrueba(ctx context.Context, v VerifyStatus, err error, m Maquinas, project uuid.UUID) Pruebas {
	if err != nil {
		return PruebasNoSeSabe
	}
	if !v.Enabled {
		return PruebasNadie
	}
	ahoraNadie := v.CanRun != nil && !*v.CanRun ||
		v.CanRun == nil && v.Untested != nil
	if ahoraNadie {
		// El registro es de la organización del proyecto y quien mira puede no ser de ella: solo sale un sí o un no.
		vista, err := m.ProjectHasRecentRunner(rls.Maintenance(ctx, "¿hay una máquina que pruebe este proyecto?"), project) // idioma: no (etiqueta interna de la base)
		switch {
		case err != nil:
			return PruebasNoSeSabe
		case !vista:
			return PruebasNadie
		}
	}
	switch {
	case v.Mode == "manual":
		return PruebasAMano
	case ahoraNadie:
		return PruebasAlConectar
	}
	return PruebasSolas
}
