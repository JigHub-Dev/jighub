package integridad

// La comprobación en segundo plano, para instalaciones grandes en las que no cabe en el plazo de una petición: corre en el
// proceso que la pide y deja el informe, sin nombres, en los ajustes de la instalación.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/rls"
)

// ClaveUltimo es el ajuste de la instalación donde queda la última comprobación en segundo plano.
const ClaveUltimo = "integridad_ultimo"

const plazoFondo = 2 * time.Hour

// Guardado es el resultado de una comprobación en segundo plano.
type Guardado struct {
	FinishedAt time.Time `json:"finished_at"`
	Report     Informe   `json:"report"`
}

// Ajustes es donde se lee lo guardado (*store.Queries).
type Ajustes interface {
	GetInstanceSetting(ctx context.Context, key string) (string, error)
}

// Ultimo es lo guardado; nil si nunca se corrió en segundo plano.
func Ultimo(ctx context.Context, a Ajustes) (*Guardado, error) {
	texto, err := a.GetInstanceSetting(ctx, ClaveUltimo)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var g Guardado
	if err := json.Unmarshal([]byte(texto), &g); err != nil {
		return nil, err
	}
	return &g, nil
}

// Fondo corre una comprobación a la vez en este proceso. El cero vale.
type Fondo struct{ corriendo atomic.Bool }

// Corriendo dice si este proceso tiene una en marcha.
func (f *Fondo) Corriendo() bool { return f.corriendo.Load() }

// Lanzar arranca la comprobación sin esperar a que termine y guarda su informe; false: ya había una en marcha.
func (f *Fondo) Lanzar(ctx context.Context, revisar func(context.Context) Informe, guardar func(context.Context, string) error) bool {
	if !f.corriendo.CompareAndSwap(false, true) {
		return false
	}
	suelto := context.WithoutCancel(ctx)
	go func() {
		defer f.corriendo.Store(false)
		defer func() { // fuera de una petición, un pánico tiraría el servidor
			if r := recover(); r != nil {
				slog.Error("integridad: la comprobación en segundo plano se cortó", "panic", r)
			}
		}()
		conLimite, cancel := context.WithTimeout(suelto, plazoFondo)
		defer cancel()
		texto, err := json.Marshal(Guardado{Report: revisar(conLimite), FinishedAt: time.Now().UTC()})
		if err == nil {
			err = guardar(rls.Maintenance(suelto, "comprobación de integridad de la instalación"), string(texto)) // idioma: no: motivo interno de RLS
		}
		if err != nil {
			slog.Warn("integridad: no se pudo guardar el informe", "error", err)
		}
	}()
	return true
}
