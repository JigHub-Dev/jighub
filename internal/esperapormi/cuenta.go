package esperapormi

// La cuenta barata para el menú y para «Inicio», y qué avisos ya salen en la lista. La cuenta sale de la misma cuenta que la
// primera página (mismas fuentes y mismos permisos) y se guarda medio minuto: pedirla en cada página no vuelve a costar.

import (
	"context"
	"hash/fnv"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

// Kinds son los tipos que puede tener una cosa (Thing.Kind), para filtrar.
func Kinds() []string {
	return []string{porrevisar.KindQuestion, porrevisar.KindProceeded, porrevisar.KindApproval, porrevisar.KindDeploy, porrevisar.KindAsked,
		porrevisar.KindVeto, porrevisar.KindSince, porrevisar.KindFree, porrevisar.KindChange, KindOutside, porrevisar.KindHeld,
		porrevisar.KindScript, porrevisar.KindBrake, porrevisar.KindTries, porrevisar.KindNoAgent, porrevisar.KindCapped,
		porrevisar.KindSaysStuck, porrevisar.KindIncident, porrevisar.KindHelpOffer, porrevisar.KindSuggestion, porrevisar.KindReport,
		porrevisar.KindAppeal, KindInvite, KindPurge, KindFix, KindClash, KindFailed}
}

// Summary es cuánto espera, sin la lista.
type Summary struct {
	Total, Stopped int
	// Snoozed son las dejadas para después, que no entran en Total; SnoozedStopped, las de ellas con alguien parado.
	Snoozed, SnoozedStopped int
	Counts                  map[string]int
	Truncated, Incomplete   bool

	covered map[string]bool
}

// Notice es un aviso de «Avisos»: su tipo, su proyecto (uuid.Nil si es de la cuenta), su asunto y su enlace desde la raíz.
type Notice struct {
	Kind    string
	Project uuid.UUID
	Subject string
	Href    string
}

func covering(kind string, project uuid.UUID, what string) string {
	return kind + "|" + project.String() + "|" + what
}

// Covers dice si lo que cuenta el aviso ya sale en lo que espera: entonces «Avisos» no lo enseña. Menciones y respuestas no
// entran nunca.
func (s Summary) Covers(n Notice) bool {
	rel := n.Href
	if n.Project != uuid.Nil { // sin /organización/proyecto
		parts := strings.SplitN(rel, "/", 4)
		rel = ""
		if len(parts) == 4 {
			rel = "/" + parts[3]
		}
	}
	switch n.Kind {
	case "review", "review_request":
		rel, _, _ = strings.Cut(rel, "#")
	case "purge_confirm":
		rel = ""
	case "despliegue", "tarea-espera", "acceso":
		rel = "=" + n.Subject
	}
	return s.covered[covering(n.Kind, n.Project, rel)]
}

// Coverable dice si algún aviso de ese tipo puede salir en lo que espera: sin ninguno no hace falta ni preguntarlo.
func Coverable(kind string) bool { return notify.AtHome(kind) }

// covers son las claves de Covers de una fila.
func covers(it porrevisar.Item) []string {
	rel := path("", it)
	k := func(kind, what string) string { return covering(kind, it.Project, what) }
	switch {
	case it.Kind == porrevisar.KindQuestion, it.Kind == porrevisar.KindProceeded:
		return []string{k("pregunta", rel)}
	case it.Kind == porrevisar.KindAsked:
		return []string{k("propuesta", rel), k("review", rel), k("review_request", rel)}
	case it.Kind == porrevisar.KindVeto, it.Kind == porrevisar.KindSince: // la versión nueva ya sale aquí
		return []string{k("propuesta", rel), k("review", rel), k("follow_version", rel)}
	case isProposal(it):
		return []string{k("propuesta", rel), k("review", rel)}
	}
	switch it.Kind {
	case porrevisar.KindChange:
		return []string{k("review", rel), k("review_request", rel)}
	case porrevisar.KindApproval:
		return []string{k("aprobacion", rel)}
	case porrevisar.KindDeploy:
		return []string{k("despliegue", "=despliegue "+it.Deployment)}
	case porrevisar.KindScript:
		return []string{k("tarea-espera", "="+tasks.HoldSubject(it.ID))}
	case porrevisar.KindBrake:
		return []string{k("presupuesto", rel), k("tope-agente", rel), k("cola-agentes", rel)}
	case porrevisar.KindTries, porrevisar.KindCapped, porrevisar.KindNoAgent:
		return []string{k("cola-agentes", rel)}
	case porrevisar.KindReport:
		return []string{k("reporte", rel)}
	case porrevisar.KindAppeal:
		return []string{k("apelacion", rel)}
	case porrevisar.KindIncident:
		return []string{k("incidente", rel)}
	case porrevisar.KindHeld:
		return []string{k("reversion", rel)}
	case KindInvite:
		return []string{k("acceso", "=acceso invitacion:"+it.ID)}
	case KindPurge:
		return []string{k("purge_confirm", "")}
	}
	return nil
}

const (
	summaryFor = 30 * time.Second
	summaries  = 2000 // cuentas guardadas como mucho; llenas, se tiran todas
)

// Cache guarda las cuentas de Summary. Una por proceso; sin ella (nil) se calcula cada vez.
type Cache struct {
	mu   sync.Mutex
	kept map[cacheKey]kept
}

type cacheKey struct {
	user, token uuid.UUID
	kind        string
	projects    uint64
}

type kept struct {
	at time.Time
	s  Summary
}

// NewCache hace una vacía.
func NewCache() *Cache { return &Cache{kept: map[cacheKey]kept{}} }

// Lo que ve cada uno depende de con qué entra y de qué proyectos alcanza hoy: las dos cosas van en la clave.
func keyOf(actor authz.Actor, visible []store.Project) cacheKey {
	k := cacheKey{user: actor.ID, kind: actor.Kind}
	if actor.Token != nil {
		k.token = actor.Token.ID
	}
	for _, p := range visible {
		h := fnv.New64a()
		h.Write(p.ID[:])
		k.projects ^= h.Sum64()
	}
	return k
}

func (c *Cache) get(k cacheKey) (Summary, bool) {
	if c == nil {
		return Summary{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.kept[k]
	return v.s, ok && time.Since(v.at) < summaryFor
}

func (c *Cache) put(k cacheKey, s Summary) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.kept) >= summaries {
		clear(c.kept)
	}
	c.kept[k] = kept{time.Now(), s}
}

// Forget tira las cuentas de una persona: tras contestar o posponer, la siguiente ya es de ahora.
func (c *Cache) Forget(user uuid.UUID) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	maps.DeleteFunc(c.kept, func(k cacheKey, _ kept) bool { return k.user == user })
}

// Summary es cuánto espera por actor: la de hace menos de medio minuto si la hay.
func (s Service) Summary(ctx context.Context, actor authz.Actor, visible []store.Project) (Summary, error) {
	k := keyOf(actor, visible)
	if got, ok := s.Cache.get(k); ok {
		return got, nil
	}
	w, err := s.walk(ctx, actor, visible, Request{})
	if err != nil {
		return Summary{}, err
	}
	out := w.summary()
	s.Cache.put(k, out)
	return out, nil
}
