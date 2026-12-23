package tope

import "context"

// Held es cuántos huecos de este Pool tiene ahora quien pide con ctx (ver Who); 0 para el propio servidor.
func (p *Pool) Held(ctx context.Context) int {
	who, known, _ := Who(ctx)
	if !known {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.by[who]
}
