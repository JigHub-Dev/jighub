// Package porrevisar arma la cola de «qué me toca revisar, por orden» de una persona o un agente
// (docs/diseno/COLA-DE-REVISION.md). La usan la web, la API, el MCP y `jh`. No guarda nada: junta lo que ya consta.
package porrevisar

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/tasks"
	"jighub/internal/textos"
	"jighub/internal/topesagente"
)

// Por qué está algo en la cola, de lo que más urge a lo que menos.
const (
	KindApproval = "aprobacion"        // un cambio retenido por una zona protegida que puedes decidir
	KindDeploy   = "despliegue"        // un despliegue que espera tu visto bueno
	KindVeto     = "cambios_tras_veto" // pediste cambios y ya hay versión nueva
	KindAsked    = "pedida"            // te pidieron revisar una propuesta
	KindChange   = "cambio"            // te pidieron revisar un @N ya entrado
	KindSince    = "desde_mi_revision" // cambió desde que la revisaste
	KindFree     = "puedes_unir"       // abierta, de otra persona, y puedes unirla
)

// Kinds son los tipos en orden de urgencia.
var Kinds = []string{KindApproval, KindDeploy, KindVeto, KindAsked, KindChange, KindSince, KindFree}

// Rank es el puesto de un tipo: 1 es lo que más urge. Uno desconocido va al final.
func Rank(kind string) int {
	if i := slices.Index(Kinds, kind); i >= 0 {
		return i + 1
	}
	return len(Kinds) + 1
}

const (
	// Max son las filas de la cola.
	Max = 200
	// maxEach son las filas que se miran de cada fuente.
	maxEach = 200
	// maxApprovalProjects acota a cuántos proyectos se les pregunta a jig por lo retenido.
	maxApprovalProjects = 20
	// approvalWindow: solo se pregunta a jig por los proyectos que avisaron de algo retenido en este tiempo.
	approvalWindow = 90 * 24 * time.Hour
)

// Item es una fila de la cola. Según el tipo lleva una propuesta (Number), un cambio (Tx) o una aprobación (Approval).
type Item struct {
	Kind    string
	Project uuid.UUID
	Number  int
	Tx      uint64
	// Trunk es el tronco de una aprobación; vacío es principal.
	Trunk, Approval string
	Title           string // lo escribió otra persona o un agente: solo texto
	Author          string // quién lo propuso o entró
	AskedBy         string // quién te lo pidió
	Note            string // la nota de la petición
	// Since es desde cuándo espera: dentro de un mismo tipo, lo más antiguo va primero.
	Since        time.Time
	Rev, SeenRev int // versión actual y la última que miraste (propuestas)
	Draft        bool
	// Deployment y Environment van en los de tipo despliegue.
	Deployment, Environment string
	// Retires dice que aprobar ese despliegue retira algo más nuevo que está puesto.
	Retires bool
	// ID y Path van en lo que solo sale en Waiting (espera.go): qué es y dónde se resuelve, desde la raíz del proyecto o, sin
	// Project, desde la del sitio.
	ID, Path string
	// Findings y Severe son los resultados de análisis de lo que se pide revisar, y cuántos graves (analisis.go).
	Findings, Severe int
	// Unmet son los umbrales de análisis que la versión de la propuesta no cumple (analisis_umbrales.go).
	Unmet int
	// TestsFailed son las pruebas que fallan según los resultados enviados (pruebas.go).
	TestsFailed int
	// About es la propuesta de la que habla una contribución retenida; 0 en lo demás.
	About int
	// Lo que solo usa quien junta con Collect. Van por puntero para que una fila se siga pudiendo comparar.
	Detail *Detail
	held   *approvals.Held
	party  *partyCheck
}

// DeployTitle es cómo se nombra un despliegue en la cola.
func DeployTitle(ctx context.Context, tx uint64, environment string) string {
	return textos.EsperaTituloDespliegue.T(ctx, tx, environment)
}

// Queue es la cola ordenada.
type Queue struct {
	Items     []Item
	Counts    map[string]int
	Truncated bool // hay más de lo que cabe
	// Incomplete: no se pudo preguntar a jig por lo retenido en algún proyecto.
	Incomplete bool
}

// Service arma la cola. JD puede faltar: entonces no salen aprobaciones.
type Service struct {
	Q     store.Querier
	Props *proposals.Service
	Authz *authz.Authorizer
	JD    *jigd.Client
	// Solo para Waiting; pueden faltar.
	Tasks     *tasks.Runs
	Limits    *topesagente.Service
	Community *community.Service // las colas de comunidad (colas.go)
}

// Queue es la cola de actor entre los proyectos `visible`, que quien llama ya comprobó que puede leer. Los archivados no salen:
// en ellos no se une ni se aprueba nada.
func (s Service) Queue(ctx context.Context, actor authz.Actor, visible []store.Project) (Queue, error) {
	byID, ids := active(visible)
	if len(ids) == 0 || actor.IsAnonymous() {
		return Order(nil, false), nil
	}
	items, truncated, incomplete, err := s.gather(ctx, actor, byID, ids, Options{Free: true})
	if err != nil {
		return Queue{}, err
	}
	out := Order(items, truncated)
	out.Incomplete = incomplete
	s.signals(ctx, actor, byID, &out)
	return out, nil
}

// active son los proyectos sin archivar, por id.
func active(visible []store.Project) (map[uuid.UUID]store.Project, []uuid.UUID) {
	byID := map[uuid.UUID]store.Project{}
	ids := make([]uuid.UUID, 0, len(visible))
	for _, p := range visible {
		if !p.ArchivedAt.Valid {
			byID[p.ID] = p
			ids = append(ids, p.ID)
		}
	}
	return byID, ids
}

// gather junta las filas de la cola sin ordenar; con withFree, también las que solo «puedes unir».
func (s Service) gather(ctx context.Context, actor authz.Actor, byID map[uuid.UUID]store.Project, ids []uuid.UUID, o Options) ([]Item, bool, bool, error) {
	mine := store.ListMyAskedProposalsParams{Me: actor.ID, ProjectIds: ids, MaxRows: o.rows()}
	open := store.ListMyReviewedOpenParams{Me: actor.ID, ProjectIds: ids, MaxRows: o.rows()}
	named := store.ListMyChangeReviewRequestsParams{ProjectIds: ids, Me: actor.ID, Handle: actor.Handle, MaxRows: o.rows()}
	var (
		asked                []store.ListMyAskedProposalsRow
		reviewed             []store.ListMyReviewedOpenRow
		requests             []store.ReviewRequest
		free, deploys, held  []Item
		incomplete, heldOver bool
	)
	// Ninguna depende de otra, así que van juntas (db.Juntas) y se suman en el orden de siempre.
	err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { asked, err = s.Q.ListMyAskedProposals(ctx, mine); return },
		func(ctx context.Context) (err error) { reviewed, err = s.Q.ListMyReviewedOpen(ctx, open); return },
		func(ctx context.Context) (err error) {
			requests, err = s.Q.ListMyChangeReviewRequests(ctx, named)
			return
		},
		func(ctx context.Context) (err error) {
			if o.Free {
				free, err = s.free(ctx, actor, byID, ids, int(o.rows()))
			}
			return
		},
		func(ctx context.Context) (err error) { deploys, err = s.deploys(ctx, actor, byID, ids, o); return },
		func(ctx context.Context) (err error) {
			held, incomplete, heldOver, err = s.approvals(ctx, actor, byID, ids, o)
			return
		})
	if err != nil {
		return nil, false, false, err
	}

	var items []Item
	truncated := len(asked) == int(o.rows()) || len(reviewed) == int(o.rows()) || len(requests) == int(o.rows()) ||
		len(deploys) == int(o.rows()) || heldOver
	for _, r := range asked {
		it := proposalItem(KindAsked, r.Proposal)
		it.AskedBy, it.Since = r.AskedBy, r.AskedAt.Time
		items = append(items, it)
	}
	// seen son las que ya miró: no vuelven a salir como «puedes unirla» aunque no haya nada nuevo.
	seen := map[proposals.ProposalRef]bool{}
	for _, r := range reviewed {
		seen[proposals.ProposalRef{Project: r.Proposal.ProjectID, Number: int(r.Proposal.Number)}] = true
		if r.SeenRev >= r.Proposal.Rev {
			continue
		}
		kind := KindSince
		if r.Decision == proposals.VerdictChanges {
			kind = KindVeto
		}
		it := proposalItem(kind, r.Proposal)
		it.SeenRev, it.Since = int(r.SeenRev), r.MovedAt.Time
		items = append(items, it)
	}
	for _, r := range requests {
		items = append(items, Item{Kind: KindChange, Project: r.ProjectID, Tx: uint64(r.Tx), AskedBy: r.RequestedByName, Note: r.Note, Since: r.CreatedAt.Time})
	}
	for _, it := range free {
		if !seen[proposals.ProposalRef{Project: it.Project, Number: it.Number}] {
			items = append(items, it)
		}
	}
	items = append(items, deploys...)
	return append(items, held...), truncated, incomplete, nil
}

func proposalItem(kind string, p store.Proposal) Item {
	return Item{Kind: kind, Project: p.ProjectID, Number: int(p.Number), Title: p.Title, Author: p.AuthorName, Rev: int(p.Rev),
		Draft: p.Draft, Since: p.UpdatedAt.Time}
}

// free son las abiertas de otras personas en los proyectos donde puede unir, con la misma regla que «Por revisar».
func (s Service) free(ctx context.Context, actor authz.Actor, byID map[uuid.UUID]store.Project, ids []uuid.UUID, most int) ([]Item, error) {
	if s.Props == nil { // una instalación de la API sin propuestas
		return nil, nil
	}
	pending, err := s.Props.AwaitingReview(ctx, ids, actor.ID)
	if err != nil {
		return nil, err
	}
	var landable []uuid.UUID
	for _, id := range pending {
		if p, ok := byID[id]; ok && s.Authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)) {
			landable = append(landable, id)
		}
	}
	list, _, err := s.Props.Across(ctx, proposals.AcrossFilter{Projects: landable, State: proposals.StateOpen, Me: actor.ID, ToReview: true, Limit: most})
	if err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(list))
	for _, x := range list {
		out = append(out, Item{Kind: KindFree, Project: x.Project, Number: x.Number, Title: x.Title, Author: x.Author.Handle, Rev: x.Rev, Since: x.UpdatedAt})
	}
	return out, nil
}

// approvals son los cambios retenidos por una zona que actor puede decidir: una persona con permiso de aprobar que no sea parte.
// Si jig no contesta por un proyecto, la cola sale sin ellos y lo dice. cut, solo con Options.Later: había más proyectos.
func (s Service) approvals(ctx context.Context, actor authz.Actor, byID map[uuid.UUID]store.Project, ids []uuid.UUID, o Options) (out []Item, incomplete, cut bool, err error) {
	if s.JD == nil || !actor.IsHuman() {
		return nil, false, false, nil
	}
	noisy, err := s.Q.ListProjectsWithEventsOfKind(ctx, store.ListProjectsWithEventsOfKindParams{ProjectIds: ids, Kind: string(notify.KindApproval),
		Since: pgtype.Timestamptz{Time: time.Now().Add(-approvalWindow), Valid: true}, MaxRows: maxApprovalProjects})
	if err != nil {
		return nil, false, false, err
	}
	cut = o.Later && len(noisy) == maxApprovalProjects
	var projects []store.Project
	for _, id := range noisy {
		if p, ok := byID[id]; ok && s.Authz.Can(ctx, actor, authz.ProjectApprove, authz.ProjectRes(p)) {
			projects = append(projects, p)
		}
	}
	type heldIn struct {
		list    []approvals.Held
		partial bool
	}
	asked := askAll(projects, func(p store.Project) (heldIn, error) {
		list, err := s.JD.Approvals(db.Sola(ctx), p.JigdProject)
		if err != nil {
			return heldIn{}, err
		}
		got := heldIn{list: make([]approvals.Held, 0, len(list))}
		for _, a := range list {
			got.list = append(got.list, approvals.Held{Approval: a})
		}
		others, err := approvals.Others(ctx, s.JD, p.JigdProject)
		if err != nil {
			slog.Warn("cola de revisión: aprobaciones de otros troncos", "proyecto", p.Slug, "error", err)
			got.partial = true
		}
		got.list = append(got.list, others...)
		return got, nil
	})
	for _, r := range asked {
		p := r.p
		if r.err != nil {
			slog.Warn("cola de revisión: aprobaciones", "proyecto", p.Slug, "error", r.err)
			incomplete = true
			continue
		}
		incomplete = incomplete || r.v.partial
		for _, h := range r.v.list {
			if !h.Pending() {
				continue
			}
			it := Item{Kind: KindApproval, Project: p.ID, Approval: h.ID, Trunk: h.Trunk, Title: tapado.Texto(h.Motive), Author: h.Agent}
			if h.CreatedMs > 0 {
				it.Since = time.UnixMilli(h.CreatedMs)
			}
			if o.Later {
				it.held = &h
			} else if party, err := s.Party(ctx, actor, p, Item{held: &h}); err != nil || party { // ante la duda, no se ofrece decidirla
				continue
			}
			out = append(out, it)
		}
	}
	return out, incomplete, cut, nil
}

// Detail es lo que una fila lleva además para quien la contesta: el issue de una pregunta y lo que se puede contestar de ella, o
// los @N de los que sospecha un incidente.
type Detail struct {
	Issue    int
	Options  []string
	Blocked  bool
	Expires  time.Time
	Fallback string
	Suspects []uint64
	Mine     bool // el incidente ya lo tienes tomado
}

// More es el Detail de la fila; vacío si no lo lleva.
func (it Item) More() Detail {
	if it.Detail == nil {
		return Detail{}
	}
	return *it.Detail
}

type key struct {
	project  uuid.UUID
	number   int
	tx       uint64
	approval string
	deploy   string
	id       string
}

// Order junta y ordena: una sola fila por propuesta, cambio o aprobación (la del tipo que más urge, sin perder quién la pidió
// ni la versión que miraste), primero por tipo y, dentro de él, lo que lleva más esperando.
func Order(items []Item, truncated bool) Queue {
	out := merge(items)
	slices.SortFunc(out, byUrgency)
	return limit(out, truncated)
}

// byAge es el orden de Waiting: lo que lleva más tiempo parado primero y, sin fecha, al final.
func byAge(items []Item, truncated bool) Queue {
	out := merge(items)
	slices.SortFunc(out, func(a, b Item) int {
		if a.Since.IsZero() != b.Since.IsZero() {
			if a.Since.IsZero() {
				return 1
			}
			return -1
		}
		if d := a.Since.Compare(b.Since); d != 0 {
			return d
		}
		return byUrgency(a, b)
	})
	return limit(out, truncated)
}

// merge deja una fila por cosa.
func merge(items []Item) []Item {
	at := map[key]int{}
	var out []Item
	for _, it := range items {
		k := key{it.Project, it.Number, it.Tx, approvals.Subject(it.Trunk, it.Approval), it.Deployment, it.ID}
		i, ok := at[k]
		if !ok {
			at[k] = len(out)
			out = append(out, it)
			continue
		}
		keep, other := out[i], it
		if Rank(other.Kind) < Rank(keep.Kind) {
			keep, other = other, keep
		}
		if keep.AskedBy == "" {
			keep.AskedBy, keep.Note = other.AskedBy, other.Note
		}
		if keep.SeenRev == 0 {
			keep.SeenRev = other.SeenRev
		}
		out[i] = keep
	}
	return out
}

func byUrgency(a, b Item) int {
	if d := Rank(a.Kind) - Rank(b.Kind); d != 0 {
		return d
	}
	if d := a.Since.Compare(b.Since); d != 0 {
		return d
	}
	if d := bytes.Compare(a.Project[:], b.Project[:]); d != 0 {
		return d
	}
	if d := a.Number - b.Number; d != 0 {
		return d
	}
	if a.Tx != b.Tx {
		if a.Tx < b.Tx {
			return -1
		}
		return 1
	}
	if d := bytes.Compare([]byte(a.Approval), []byte(b.Approval)); d != 0 {
		return d
	}
	return strings.Compare(a.ID, b.ID)
}

func limit(out []Item, truncated bool) Queue {
	q := Queue{Items: out, Counts: map[string]int{}, Truncated: truncated}
	if len(q.Items) > Max {
		q.Items, q.Truncated = q.Items[:Max], true
	}
	for _, it := range q.Items {
		q.Counts[it.Kind]++
	}
	return q
}

// Only deja las filas de un tipo; vacío, todas. Las cuentas siguen siendo las de la cola entera.
func (q Queue) Only(kind string) Queue {
	if kind == "" {
		return q
	}
	q.Items = slices.DeleteFunc(slices.Clone(q.Items), func(it Item) bool { return it.Kind != kind })
	return q
}
