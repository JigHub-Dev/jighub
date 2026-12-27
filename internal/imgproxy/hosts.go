package imgproxy

import (
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
)

// Tope por destino: el proxy no sirve para pedirle a un tercero más de lo que cuesta enseñar sus imágenes, aunque cambien
// la ruta o la consulta para saltarse la caché. Se cuenta por dominio registrable (los subdominios suman juntos) y por
// minuto, en este proceso.

// bytesPerHostPerMinute es lo que se descarga como mucho de un dominio por minuto cuando hay tope.
const bytesPerHostPerMinute = 64 << 20

type hostUse struct {
	since time.Time
	n     int
	bytes int
}

// HostLimitError es que ese destino ya dio lo suyo este minuto.
type HostLimitError struct{ Wait time.Duration }

func (e *HostLimitError) Error() string {
	return "se han pedido demasiadas imágenes de ese sitio: vuelve a cargar la página dentro de un minuto" // idioma: no: respuesta de una imagen, no la lee nadie
}

func hostKey(host string) string {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if _, err := netip.ParseAddr(host); err == nil {
		return host
	}
	if d, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return d
	}
	return host
}

// use da la cuenta del minuto en curso de un destino. Con p.mu tomado.
func (p *Proxy) use(host string) *hostUse {
	now, key := p.now(), hostKey(host)
	if len(p.hosts) > 2000 { // no crece sin fin
		for k, h := range p.hosts {
			if now.Sub(h.since) >= time.Minute {
				delete(p.hosts, k)
			}
		}
	}
	h := p.hosts[key]
	if h == nil || now.Sub(h.since) >= time.Minute {
		h = &hostUse{since: now}
		p.hosts[key] = h
	}
	return h
}

// takeHost cuenta una descarga contra el tope de su destino.
func (p *Proxy) takeHost(host string) error {
	if p.PerHostPerMinute <= 0 {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	h := p.use(host)
	if h.n >= p.PerHostPerMinute || h.bytes >= bytesPerHostPerMinute {
		return &HostLimitError{Wait: h.since.Add(time.Minute).Sub(p.now())}
	}
	h.n++
	return nil
}

func (p *Proxy) spent(host string, bytes int) {
	if p.PerHostPerMinute <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.use(host).bytes += bytes
}
