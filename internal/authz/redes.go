package authz

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Redes de una organización (docs/diseno/redes-de-organizacion.md): la organización dice desde qué direcciones se usa lo
// suyo. Fuera de ellas, la cuenta que tiene con qué entrar (miembro, rol en un proyecto suyo o administración de la
// instalación) cuenta como nadie: le queda lo público. Quien no tiene ningún vínculo no cambia.
//
// El servidor anota en el contexto de cada petición de dónde viene (WithOrigin) y, al comprobar la credencial, de quién es
// (Identify). Sin origen (trabajos en segundo plano) no hay recorte. Con origen y sin nadie identificado (una máquina, un
// gancho entrante) se recorta a cualquiera. Con alguien identificado, preguntar por OTRA cuenta no la recorta: su red no se
// sabe y la petición no es suya.

// NetworkBlocked es la razón de un rechazo por red.
const NetworkBlocked = "la organización solo admite el acceso desde sus redes" // idioma: no (la razón; ReasonLabelIn la traduce)

// MaxNetworks es cuántos rangos caben en una organización.
const MaxNetworks = 100

// originCacheTTL es cuánto vale lo ya preguntado dentro de una petición. Corto: un flujo en vivo dura horas.
const originCacheTTL = 5 * time.Second

type originKey struct{}

type netKey struct{ org, account uuid.UUID }

type netAnswer struct {
	outside bool
	at      time.Time
}

type origin struct {
	addr netip.Addr

	mu       sync.Mutex
	who      []uuid.UUID
	seen     map[netKey]netAnswer
	rejected []Rejection
	// Lo mismo para los tokens sin autorizar con SSO (sso_tokens.go).
	ssoSeen     map[ssoKey]netAnswer
	ssoRejected []Rejection
	cutSeen     map[ssoKey]netAnswer
}

// Rejection es un recorte de esta petición (por red o por SSO): a qué cuenta y en qué organización.
type Rejection struct {
	Org     uuid.UUID
	Account uuid.UUID
	Kind    string
	TokenID *uuid.UUID
}

// WithOrigin anota de qué dirección viene la petición; addr puede llevar puerto. Lo que no se entienda no está en ninguna
// lista, así que queda fuera.
func WithOrigin(ctx context.Context, addr string) context.Context {
	return context.WithValue(ctx, originKey{}, &origin{addr: ParseClientAddr(addr)})
}

// WithoutOrigin quita el origen: para preguntar qué puede alguien en general (una política que sigue valiendo, a quién se
// avisa), no qué puede hacer esta petición.
func WithoutOrigin(ctx context.Context) context.Context {
	return context.WithValue(ctx, originKey{}, (*origin)(nil))
}

func originOf(ctx context.Context) *origin {
	o, _ := ctx.Value(originKey{}).(*origin)
	return o
}

// HasOrigin dice si el contexto ya lleva el origen de una petición.
func HasOrigin(ctx context.Context) bool { return originOf(ctx) != nil }

// Aparte es ctx con el mismo origen pero anotando sus rechazos en otra lista: para calcular antes de tiempo algo que no
// puede cambiar todavía la respuesta (quien mira Rejections es «no existe»). pasar los anota en el contexto que se le dé.
func Aparte(ctx context.Context) (context.Context, func(to context.Context)) {
	o := originOf(ctx)
	if o == nil {
		return ctx, func(context.Context) {}
	}
	o.mu.Lock()
	a := &origin{addr: o.addr, who: slices.Clone(o.who)}
	o.mu.Unlock()
	return context.WithValue(ctx, originKey{}, a), func(to context.Context) {
		t := originOf(to)
		if t == nil {
			return
		}
		a.mu.Lock()
		found := slices.Clone(a.rejected)
		a.mu.Unlock()
		t.mu.Lock()
		defer t.mu.Unlock()
		for _, r := range found {
			if !slices.ContainsFunc(t.rejected, func(x Rejection) bool { return x.Org == r.Org && x.Account == r.Account }) {
				t.rejected = append(t.rejected, r)
			}
		}
	}
}

// Identify anota de quién es la credencial con la que viene la petición. Hay que llamarlo donde se comprueba una.
func Identify(ctx context.Context, account uuid.UUID) {
	o := originOf(ctx)
	if o == nil || account == uuid.Nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if !slices.Contains(o.who, account) {
		o.who = append(o.who, account)
	}
}

// Rejections son los recortes por red que ha habido en la petición, uno por cuenta y organización.
func Rejections(ctx context.Context) []Rejection {
	o := originOf(ctx)
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.rejected)
}

// ParseClientAddr lee una dirección, con o sin puerto. Una IPv4 escrita como IPv6 (::ffff:a.b.c.d) queda como IPv4.
func ParseClientAddr(s string) netip.Addr {
	s = strings.TrimSpace(s)
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}
	}
	return a.WithZone("").Unmap()
}

// ParseNetwork lee una dirección suelta o un rango en notación CIDR y lo deja en su forma canónica.
func ParseNetwork(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "/") {
		a, err := netip.ParseAddr(s)
		if err != nil || a.Zone() != "" {
			return netip.Prefix{}, idioma.NuevoError(textos.OrgENoEsDireccion)
		}
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, idioma.NuevoError(textos.OrgENoEsRango)
	}
	a, bits := p.Addr(), p.Bits()
	if a.Is4In6() {
		if bits < 96 {
			return netip.Prefix{}, idioma.NuevoError(textos.OrgERangoMapeado)
		}
		a, bits = a.Unmap(), bits-96
	}
	return netip.PrefixFrom(a, bits).Masked(), nil
}

// InNetworks dice si la dirección está en alguno de los rangos. Un rango que no se entienda no deja entrar a nadie.
func InNetworks(addr netip.Addr, networks []string) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.WithZone("").Unmap()
	for _, s := range networks {
		if p, err := ParseNetwork(s); err == nil && p.Contains(addr) {
			return true
		}
	}
	return false
}

// fromOutside dice si a quien actúa se le recorta esa organización por la red. Sin poder comprobarlo, sí.
func (a *Authorizer) fromOutside(ctx context.Context, actor Actor, org uuid.UUID) bool {
	_, outside, err := a.fromNetwork(ctx, actor, org)
	return err != nil || outside
}

// fromNetwork es quien actúa visto desde las redes de la organización del recurso: nadie, si hay que recortarlo.
func (a *Authorizer) fromNetwork(ctx context.Context, actor Actor, org uuid.UUID) (Actor, bool, error) {
	o := originOf(ctx)
	if o == nil || actor.IsAnonymous() || org == uuid.Nil {
		return actor, false, nil
	}
	key := netKey{org, actor.ID}
	o.mu.Lock()
	// Se pregunta por otra cuenta: la red de esta petición no dice nada de ella.
	if len(o.who) > 0 && !slices.Contains(o.who, actor.ID) {
		o.mu.Unlock()
		return actor, false, nil
	}
	got, known := o.seen[key]
	o.mu.Unlock()
	if !known || time.Since(got.at) >= originCacheTTL {
		outside, err := a.outsideNetworks(ctx, actor, org, o.addr)
		if err != nil {
			return Anonymous(), true, err
		}
		got = netAnswer{outside: outside, at: time.Now()}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.seen == nil {
		o.seen = map[netKey]netAnswer{}
	}
	o.seen[key] = got
	if !got.outside {
		return actor, false, nil
	}
	if !slices.ContainsFunc(o.rejected, func(r Rejection) bool { return r.Org == org && r.Account == actor.ID }) {
		r := Rejection{Org: org, Account: actor.ID, Kind: actor.Kind}
		if actor.Token != nil {
			id := actor.Token.ID
			r.TokenID = &id
		}
		o.rejected = append(o.rejected, r)
	}
	return Anonymous(), true, nil
}

// unreadNetworks dice si fromNetwork iría a la base por las redes de org: con las mismas condiciones que él.
func unreadNetworks(ctx context.Context, actor Actor, org uuid.UUID) bool {
	o := originOf(ctx)
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.who) > 0 && !slices.Contains(o.who, actor.ID) {
		return false
	}
	got, known := o.seen[netKey{org, actor.ID}]
	return !known || time.Since(got.at) >= originCacheTTL
}

// readNetworks son las redes de la organización y lo que actor es en ella. Las reglas de otra organización no se pueden quedar
// sin ver: no verlas sería dejar pasar.
func (a *Authorizer) readNetworks(ctx context.Context, actor Actor, org uuid.UUID) (row store.GetOrgNetworksForRow, err error) {
	err = seeingOrg(ctx, org, "authz: redes de la organización", func(ctx context.Context) error { // idioma: no
		row, err = a.q.GetOrgNetworksFor(ctx, store.GetOrgNetworksForParams{OrgID: org, UserID: actor.ID})
		return err
	})
	return row, err
}

func (a *Authorizer) outsideNetworks(ctx context.Context, actor Actor, org uuid.UUID, addr netip.Addr) (bool, error) {
	row, err := a.readNetworks(ctx, actor, org)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return (row.Tied || actor.Admin) && !InNetworks(addr, row.Cidrs), nil
}
