// Package subidas limita cuántas subidas a la vez admite una cuenta: el tamaño de cada petición ya tiene tope, y con este tampoco
// se multiplica abriendo muchas a la vez.
package subidas

import (
	"context"
	"sync"

	"jighub/internal/textos"
)

// PorCuenta es el máximo de subidas simultáneas de una cuenta.
const PorCuenta = 3

// Full es lo que se contesta a quien ya las tiene todas en marcha, en la web y en la API.
var Full = FullIn(textos.ProyectoBaseBEnEspanol)

// FullIn es Full en el idioma de ctx.
func FullIn(ctx context.Context) string { return textos.ProyectoBaseBSubidas.T(ctx, PorCuenta) }

// Puerta cuenta las subidas en marcha de cada cuenta. Su valor cero sirve.
type Puerta struct {
	mu sync.Mutex
	en map[string]int
}

// Cuentas es la puerta de la instalación: la web y la API cuentan juntas.
var Cuentas Puerta

// Entrar aparta un hueco para la cuenta; false si ya tiene PorCuenta en marcha. salir se llama siempre al terminar.
func (p *Puerta) Entrar(cuenta string) (salir func(), ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.en[cuenta] >= PorCuenta {
		return func() {}, false
	}
	if p.en == nil {
		p.en = map[string]int{}
	}
	p.en[cuenta]++
	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.en[cuenta]--; p.en[cuenta] <= 0 {
				delete(p.en, cuenta)
			}
		})
	}, true
}
