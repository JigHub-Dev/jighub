package terminal

import (
	"net/http"
	"net/url"
	"sync"
)

// lecturaAdelantada es un GET que se pide junto a otros.
type lecturaAdelantada struct {
	ruta string
	q    url.Values
}

// aLaVez pide de golpe varios GET y devuelve con qué leerlos después: con la red de por medio cuestan lo que el más lento y no
// la suma. Lo que no salga a la primera (corte, sesión caducada, límite) se pide al leerlo como siempre, con sus reintentos.
func (p *peticion) aLaVez(pedidos []lecturaAdelantada) func(ruta string, q url.Values) ([]byte, error) {
	var mu sync.Mutex
	listas := map[string]*respuesta{}
	// La sesión se lee y se renueva aquí, una vez: de golpe solo salen las peticiones.
	if s, err := p.sesionVigente(""); err == nil {
		cab := map[string]string{"Authorization": "Bearer " + s.Token}
		ctx := sinReintentos(p.ctx)
		var wg sync.WaitGroup
		for _, l := range pedidos {
			wg.Go(func() {
				if r, err := pedir(ctx, p.e.Transporte, s.Servidor, http.MethodGet, l.ruta, l.q, nil, cab); err == nil {
					mu.Lock()
					defer mu.Unlock()
					listas[l.ruta] = r
				}
			})
		}
		wg.Wait()
	}
	return func(ruta string, q url.Values) ([]byte, error) {
		r := listas[ruta]
		switch {
		case r == nil || r.estado == http.StatusUnauthorized || r.estado == http.StatusTooManyRequests || r.estado >= http.StatusInternalServerError:
			return p.api(http.MethodGet, ruta, q, nil)
		case r.estado < 200 || r.estado > 299:
			return nil, errorAPI(r)
		}
		return r.datos, nil
	}
}
