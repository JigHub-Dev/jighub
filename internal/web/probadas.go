package web

// El límite por dirección es para quien no se sabe quién es. Con sesión o token verificados se cobra a la cuenta, aunque el
// equipo entero salga por una sola IP. probadas recuerda qué credenciales se verificaron hace poco, solo para elegir el
// cupo: cada petición se sigue autenticando igual, y la que deja de valer se olvida y vuelve a contar contra su dirección.

import (
	"crypto/sha256"
	"net/http"
	"sync"
	"time"

	"jighub/internal/auth"
	"jighub/internal/tope"
)

const (
	provenTTL = 5 * time.Minute
	provenMax = 20000
)

type provenEntry struct {
	account string
	until   time.Time
}

// provenCreds guarda huellas (nunca la credencial), hasta provenMax y durante provenTTL.
type provenCreds struct {
	mu sync.Mutex
	m  map[[sha256.Size]byte]provenEntry
}

// credential es la huella de lo que la petición trae para identificarse y de qué clase es; by vacío: no trae nada.
func credential(r *http.Request) (sum [sha256.Size]byte, by string) {
	if h := r.Header.Get("Authorization"); h != "" {
		return sha256.Sum256([]byte("h:" + h)), tope.ByHeader
	}
	if c, err := r.Cookie(auth.CookieName); err == nil && c.Value != "" {
		return sha256.Sum256([]byte("c:" + c.Value)), tope.ByCookie
	}
	return sum, ""
}

func (p *provenCreds) account(sum [sha256.Size]byte) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.m[sum]
	if !ok || time.Now().After(e.until) {
		delete(p.m, sum)
		return ""
	}
	return e.account
}

func (p *provenCreds) put(sum [sha256.Size]byte, account string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil || len(p.m) >= provenMax {
		p.m = map[[sha256.Size]byte]provenEntry{}
	}
	p.m[sum] = provenEntry{account, time.Now().Add(provenTTL)}
}

func (p *provenCreds) drop(sum [sha256.Size]byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.m, sum)
}

// refund devuelve la petición contada a key: quien resultó identificarse no gasta del cupo de su dirección.
func (l *windowLimiter) refund(key string) {
	key = tope.OriginKey(key)
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.m[key]; w != nil && w.N > 0 {
		w.N--
	}
}
