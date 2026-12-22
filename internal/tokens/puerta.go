package tokens

import (
	"context"
	"log/slog"
	"time"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// La puerta de entrada: una sola comprobación de «¿puede esta cuenta entrar cambios ahora en este proyecto?». La usan los
// horarios y topes de agentes y las ventanas de congelación. Se frena no dando `land` en el token hacia jigd (vive 5
// minutos): leer sigue igual. El alcance de jigd es por proyecto, así que no distingue troncos; lo que entra por el socket
// local de una persona no pasa por aquí.

// Veto dice por qué una cuenta no puede entrar ahora.
type Veto struct {
	Motivo string    // frase completa para la persona y el agente, sin nombres internos
	Hasta  time.Time // cuándo vuelve a poder; cero si no se sabe
}

// Freno es una regla que puede cerrar la entrada. Devuelve nil si no se opone. No escribe: se llama en cada token.
type Freno func(ctx context.Context, actor authz.Actor, p store.Project, ahora time.Time) (*Veto, error)

// PuedeEntrar pregunta a todos los frenos y devuelve el primer veto, o nil. Si un freno no se puede comprobar, se frena.
// No mira permisos: eso es authz.Can. Quien entre cambios por jighub (web o API) la llama también.
func (e *Exchanger) PuedeEntrar(ctx context.Context, actor authz.Actor, p store.Project) *Veto {
	ahora := e.now()
	for _, f := range e.Frenos {
		v, err := f(ctx, actor, p, ahora)
		if err != nil {
			slog.WarnContext(ctx, "puerta de entrada: no se pudo comprobar", "proyecto", p.JigdProject, "error", err)
			return &Veto{Motivo: "No se pudo comprobar si ahora se puede entrar. Vuelve a intentarlo en unos minutos."}
		}
		if v != nil {
			return v
		}
	}
	return nil
}
