package proposals

import (
	"slices"
	"sync"
)

const (
	maxKicks         = 16   // subidas a troncos corriendo a la vez
	maxKicksPerPayer = 3    // de ellas, las de una misma cuenta: la que paga
	maxKicksWaiting  = 1024 // y las que esperan hueco
)

// kick es una subida que espera hueco.
type kick struct {
	key, payer string
	run        func()
}

// kicks junta las subidas en segundo plano: por propuesta corre una y, si llegan más mientras tanto, una sola después con lo
// último. Así una ráfaga de peticiones no deja una goroutine por cada una, todas esperando memoria o el cerrojo. Una cuenta no
// pasa de maxKicksPerPayer a la vez; lo que no tiene hueco espera y arranca cuando queda uno.
type kicks struct {
	mu      sync.Mutex
	next    map[string]func() // la clave está mientras haya goroutine para ella; su valor es lo que queda por correr
	payer   map[string]string // quién paga cada clave en marcha
	held    map[string]int    // cuántas hay en marcha por cuenta
	waiting []kick            // en orden de llegada, una por clave
}

// add apunta run para key, a cuenta de payer; start=true dice que hay que arrancar una goroutine que llame a drain. Con la cola
// de espera llena se deja pasar: la subida no queda anotada y ReconcileTrunks la vuelve a lanzar.
func (k *kicks) add(key, payer string, run func()) (start bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, running := k.next[key]; running {
		k.next[key] = run
		return false
	}
	if i := k.waitingAt(key); i >= 0 {
		k.waiting[i].run = run
		return false
	}
	if len(k.next) < maxKicks && k.held[payer] < maxKicksPerPayer {
		k.start(kick{key, payer, run})
		return true
	}
	if len(k.waiting) < maxKicksWaiting {
		k.waiting = append(k.waiting, kick{key, payer, run})
	}
	return false
}

func (k *kicks) waitingAt(key string) int {
	return slices.IndexFunc(k.waiting, func(w kick) bool { return w.key == key })
}

// queued dice si la clave ya corre o espera hueco.
func (k *kicks) queued(key string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	_, running := k.next[key]
	return running || k.waitingAt(key) >= 0
}

// start ocupa un hueco. Con mu tomado.
func (k *kicks) start(w kick) {
	if k.next == nil {
		k.next, k.payer, k.held = map[string]func(){}, map[string]string{}, map[string]int{}
	}
	k.next[w.key], k.payer[w.key] = w.run, w.payer
	k.held[w.payer]++
}

// finish suelta el hueco de key y ocupa uno con la que espera de la cuenta que menos tiene en marcha. Con mu tomado.
func (k *kicks) finish(key string) (next string, ok bool) {
	payer := k.payer[key]
	delete(k.next, key)
	delete(k.payer, key)
	if k.held[payer]--; k.held[payer] <= 0 {
		delete(k.held, payer)
	}
	best := -1
	for i, w := range k.waiting {
		if k.held[w.payer] < maxKicksPerPayer && (best < 0 || k.held[w.payer] < k.held[k.waiting[best].payer]) {
			best = i
		}
	}
	if best < 0 || len(k.next) >= maxKicks {
		return "", false
	}
	w := k.waiting[best]
	k.waiting = slices.Delete(k.waiting, best, best+1)
	k.start(w)
	return w.key, true
}

// drain corre lo apuntado para key y, al acabar, lo que esperaba hueco, hasta que no quede nada.
func (k *kicks) drain(key string) {
	for {
		k.mu.Lock()
		run := k.next[key]
		if run != nil {
			k.next[key] = nil
			k.mu.Unlock()
			run()
			continue
		}
		next, ok := k.finish(key)
		k.mu.Unlock()
		if !ok {
			return
		}
		key = next
	}
}
