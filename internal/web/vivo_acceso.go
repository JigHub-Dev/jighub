package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Un flujo SSE dura horas: el permiso se vuelve a preguntar mientras está abierto, no solo al conectar. Quien sale, baja o
// pierde la sesión deja de recibir como mucho en liveRecheck desde la siguiente señal, o en el siguiente latido. La respuesta se
// comparte liveRecheck entre los flujos de la misma sesión y proyecto, y hay un tope de flujos abiertos por cuenta y por IP.

const (
	liveRecheck = 5 * time.Second
	liveGrace   = time.Minute // con la base fallando se mantiene lo último que se supo, no más que esto

	liveStreamsPerUser = 20
	liveStreamsPerIP   = 100
)

// liveState es lo que comparten los flujos: las respuestas recientes y cuántos hay abiertos. El valor cero sirve.
type liveState struct {
	recheck time.Duration // cuánto vale una respuesta guardada; 0: liveRecheck
	once    sync.Once
	Seen    *cache `json:"-"`
	mu      sync.Mutex
	open    map[string]int
}

func (l *liveState) cache() *cache {
	l.once.Do(func() {
		l.Seen = newCache(4096)
		l.Seen.limit = maxLiveBytes
	})
	return l.Seen
}

func (l *liveState) ttl() time.Duration {
	if l.recheck > 0 {
		return l.recheck
	}
	return liveRecheck
}

// take reserva un flujo en cada clave, o en ninguna.
func (l *liveState) take(limits map[string]int) (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open == nil {
		l.open = map[string]int{}
	}
	for k, max := range limits {
		if l.open[k] >= max {
			return nil, false
		}
	}
	for k := range limits {
		l.open[k]++
	}
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		for k := range limits {
			if l.open[k]--; l.open[k] <= 0 {
				delete(l.open, k)
			}
		}
	}, true
}

// streamSlot reserva sitio para un flujo en vivo; sin sitio responde 429. Quien lo recibe llama a release al cerrar.
func (s *Server) streamSlot(w http.ResponseWriter, r *http.Request) (release func(), ok bool) {
	limits := map[string]int{"ip:" + tope.OriginKey(clientIP(r)): liveStreamsPerIP}
	if u, logged := s.sessionUser(r); logged { // con sesión, por cuenta: un equipo tras una sola IP no comparte el cupo
		tope.Proven(r.Context(), tope.ByCookie, u.ID.String())
		limits = map[string]int{"u:" + u.ID.String(): liveStreamsPerUser}
	}
	if release, ok = s.streams.take(limits); !ok {
		w.Header().Set("Retry-After", "60")
		http.Error(w, fmt.Sprintf("demasiadas páginas en vivo abiertas a la vez (el máximo es %d por cuenta y %d por dirección): cierra alguna pestaña", liveStreamsPerUser, liveStreamsPerIP), http.StatusTooManyRequests)
	}
	return release, ok
}

// sessionUser es currentUser sin apuntar actividad: un flujo abierto no es la persona usando su sesión.
func (s *Server) sessionUser(r *http.Request) (store.User, bool) {
	c, err := r.Cookie(auth.CookieName)
	if err != nil {
		return store.User{}, false
	}
	u, err := s.auth.UserFor(r.Context(), c.Value)
	return u, err == nil
}

// liveAccess es una respuesta guardada; at es cuándo se preguntó, para que quien la toma prestada no le alargue la vida.
type liveAccess struct {
	view, member bool
	At           time.Time `json:"-"`
}

// liveView vuelve a mirar si quien abrió el flujo de un proyecto puede seguir viéndolo y si sigue siendo de él.
type liveView struct {
	s        *Server
	r        *http.Request
	ProjectV store.Project `json:"-"`
	At       time.Time     `json:"-"`
	ok       bool
	member   bool
	lost     bool // dejó de ser del proyecto con el flujo abierto: se corta, y al reconectar entra con lo que hoy le toca
}

func (s *Server) liveView(r *http.Request, p store.Project) *liveView {
	return &liveView{s: s, r: r, ProjectV: p}
}

// read pregunta a la base. Un error no es «sin acceso»: se devuelve para que quien llama decida.
func (v *liveView) read(token string) (liveAccess, error) {
	none := liveAccess{At: time.Now()}
	// La respuesta se comparte entre flujos: que uno se cierre no debe fallarles la consulta a los demás.
	ctx := rls.WithOrg(db.Forgetful(context.WithoutCancel(v.r.Context())), v.ProjectV.OrgID)
	var up *store.User
	if token != "" {
		u, err := v.s.auth.UserFor(ctx, token)
		if errors.Is(err, pgx.ErrNoRows) {
			return none, nil // la sesión se cerró: se desactivó, salió o la borró
		}
		if err != nil {
			return none, err
		}
		up = &u
	}
	p, err := v.s.q.GetProjectByID(ctx, v.ProjectV.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return none, nil
	}
	if err != nil {
		return none, err
	}
	d, err := v.s.authz.Decide(ctx, actorOf(up), authz.ProjectRead, authz.ProjectRes(p))
	if err != nil || !d.Allowed {
		return none, err
	}
	return liveAccess{view: true, member: v.s.isMember(ctx, p, up), At: none.At}, nil
}

// allowed dice si el flujo puede seguir; pregunta la primera vez y cuando la última respuesta ya es vieja.
func (v *liveView) Allowed() bool {
	ttl := v.s.streams.ttl()
	if !v.At.IsZero() && time.Since(v.At) < ttl {
		return v.ok
	}
	token := ""
	if c, err := v.r.Cookie(auth.CookieName); err == nil {
		token = c.Value
	}
	sum := sha256.Sum256([]byte(token))
	// La dirección va en la clave: la respuesta de dentro de las redes de la organización no vale para quien está fuera.
	a, err := memo(v.s.streams.cache(), hex.EncodeToString(sum[:])+":"+v.ProjectV.ID.String()+":"+clientIP(v.r), ttl,
		func() (liveAccess, error) { return v.read(token) })
	if err != nil {
		return v.ok && time.Since(v.At) < liveGrace
	}
	v.lost = v.lost || v.member && !a.member
	v.At, v.ok, v.member = a.At, a.view && !v.lost, a.member
	return v.ok
}
