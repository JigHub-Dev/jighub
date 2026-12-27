package tokens

import (
	"context"
	"log/slog"
	"time"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// La puerta de entrada: una sola comprobación de «¿puede esta cuenta entrar cambios ahora en este proyecto?». La usan los
// horarios y topes de agentes y las ventanas de congelación. Se frena no dando `land` en el token hacia jigd (vive 5
// minutos): leer sigue igual. Lo que cierra solo unos troncos va aparte (troncos.go). Lo que entra por el socket local de una
// persona no pasa por aquí.

// Veto dice por qué una cuenta no puede entrar ahora.
type Veto struct {
	Motivo string    // frase completa para la persona y el agente, sin nombres internos
	Hasta  time.Time // cuándo vuelve a poder; cero si no se sabe
	// DejaPropuestas: no cierra los troncos `propuesta/...`, así que el token lleva el `land` de esos (puertaDelToken).
	DejaPropuestas bool
	Codigo         string // código propio de la API; vacío, `cannot_land_now`
	// Dicho escribe Motivo en el idioma de ctx; nil: solo hay Motivo. Lo usa Decir.
	Dicho func(context.Context) string
}

// Decir es Motivo en el idioma de ctx, para la web. La API y MCP siguen leyendo Motivo, en español.
func (v Veto) Decir(ctx context.Context) string {
	if v.Dicho == nil {
		return v.Motivo
	}
	return v.Dicho(ctx)
}

// vetoFijo es el veto de un texto sin datos.
func vetoFijo(t idioma.Texto) *Veto { return &Veto{Motivo: t.En(idioma.ES), Dicho: t.T} }

// Freno es una regla que puede cerrar la entrada. Devuelve nil si no se opone. No escribe: se llama en cada token.
type Freno func(ctx context.Context, actor authz.Actor, p store.Project, ahora time.Time) (*Veto, error)

// PuedeEntrar pregunta a todos los frenos y devuelve el primer veto, o nil. Si un freno no se puede comprobar, se frena.
// No mira permisos: eso es authz.Can. Quien entre cambios por jighub (web o API) la llama también.
func (e *Exchanger) PuedeEntrar(ctx context.Context, actor authz.Actor, p store.Project) *Veto {
	if v := e.SoloRecibeVeto(ctx, p); v != nil {
		return v
	}
	ahora := e.now()
	for _, f := range e.Frenos {
		v, err := f(ctx, actor, p, ahora)
		if err != nil {
			slog.WarnContext(ctx, "puerta de entrada: no se pudo comprobar", "proyecto", p.JigdProject, "error", err)
			return vetoFijo(textos.CuentasTokensNoSePudoPuerta)
		}
		if v != nil {
			return v
		}
	}
	return nil
}

// SoloRecibeVeto es el veto de un proyecto enlazado (`jig push`). No va en Frenos: la subida pide `land` en su token.
func (e *Exchanger) SoloRecibeVeto(ctx context.Context, p store.Project) *Veto {
	if e.SoloRecibe == nil || !e.SoloRecibe(ctx, p.JigdProject) {
		return nil
	}
	return &Veto{Motivo: authz.ReceiveOnlyPhrase, Codigo: authz.ReceiveOnlyCode}
}

// puertaDelToken es PuedeEntrar para firmar un token. cerrada: no va ningún `land`. propuestas no es nil si hay quien se opone
// pero todos dejan los troncos de las propuestas.
func (e *Exchanger) puertaDelToken(ctx context.Context, actor authz.Actor, p store.Project) (cerrada bool, propuestas *Veto) {
	ahora := e.now()
	for _, f := range e.Frenos {
		v, err := f(ctx, actor, p, ahora)
		if err != nil {
			slog.WarnContext(ctx, "puerta de entrada: no se pudo comprobar", "proyecto", p.JigdProject, "error", err)
			return true, nil
		}
		if v == nil {
			continue
		}
		if !v.DejaPropuestas {
			return true, nil
		}
		if propuestas == nil {
			propuestas = v
		}
	}
	return false, propuestas
}
