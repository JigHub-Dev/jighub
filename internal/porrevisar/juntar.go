package porrevisar

// Lo que junta la cola, sin cortar ni ordenar, para quien la presenta de otra manera (internal/esperapormi): las mismas fuentes
// y las mismas reglas, con cuánto mira cada una a elección.

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/deployments"
	"jighub/internal/enclaro"
	"jighub/internal/incidentes"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// KindIncident es un incidente del verificador abierto que nadie tiene tomado (o lo tienes tú). Solo sale con Options.Incidents.
const KindIncident = "incidente"

// Options cambia qué junta Collect y cuánto mira. El valor cero es lo de Waiting.
type Options struct {
	// Free añade lo que puedes revisar sin que nadie te lo pida.
	Free bool
	// Incidents añade los incidentes abiertos sin dueño o tuyos.
	Incidents bool
	// Rows son las filas que se traen de cada fuente; 0, las de la cola.
	Rows int
	// Projects acota a cuántos proyectos se mira en las fuentes que cuestan varias consultas por proyecto; 0, las de la cola.
	Projects int
	// Later no mira fila a fila si eres parte de lo que vas a aprobar: quien llama lo pregunta con Party sobre lo que enseñe.
	Later bool
}

func (o Options) rows() int32 {
	if o.Rows > 0 {
		return int32(o.Rows)
	}
	return maxEach
}

// Collected es lo juntado: una fila por cosa, sin orden.
type Collected struct {
	Items                 []Item
	Truncated, Incomplete bool
	// Skipped son los proyectos que Options.Projects dejó sin mirar.
	Skipped int
}

// Collect junta lo que espera por actor entre los proyectos `visible`, que quien llama ya comprobó que puede leer.
func (s Service) Collect(ctx context.Context, actor authz.Actor, visible []store.Project, o Options) (Collected, error) {
	byID, ids := active(visible)
	if len(ids) == 0 || actor.IsAnonymous() {
		return Collected{}, nil
	}
	items, truncated, incomplete, err := s.gather(ctx, actor, byID, ids, o)
	if err != nil {
		return Collected{}, err
	}
	w := &waiting{Service: s, ctx: ctx, actor: actor, byID: byID, ids: ids, o: o, items: items, truncated: truncated, incomplete: incomplete,
		cache: map[mayKey]bool{}}
	if actor.IsHuman() {
		if err := w.own(); err != nil {
			return Collected{}, err
		}
	}
	return Collected{Items: merge(w.items), Truncated: w.truncated, Incomplete: w.incomplete, Skipped: w.skipped}, nil
}

// own añade lo que solo espera a una persona. Cada fuente pregunta por su cuenta, así que van juntas (db.Juntas): apunta cada
// una en su copia y se suman en el orden de siempre.
func (w *waiting) own() error {
	sources := []func(*waiting) error{(*waiting).questions, (*waiting).proceeded, (*waiting).heldPosts, (*waiting).heldReverts,
		(*waiting).scripts, (*waiting).budgets, (*waiting).halts, (*waiting).cut, (*waiting).paused, (*waiting).agents, (*waiting).tries, (*waiting).unmatched,
		(*waiting).capped, (*waiting).saysStuck, (*waiting).queues}
	parts := make([]waiting, len(sources))
	reads := make([]func(context.Context) error, len(sources))
	for i, source := range sources {
		parts[i] = waiting{Service: w.Service, actor: w.actor, byID: w.byID, ids: w.ids, o: w.o, cache: map[mayKey]bool{}}
		reads[i] = func(ctx context.Context) error {
			parts[i].ctx = ctx
			return source(&parts[i])
		}
	}
	if err := db.Juntas(w.ctx, reads...); err != nil {
		return err
	}
	for _, p := range parts {
		w.items = append(w.items, p.items...)
		w.truncated = w.truncated || p.truncated
		w.incomplete = w.incomplete || p.incomplete
		w.skipped += p.skipped
	}
	return nil
}

// partyCheck es lo que falta mirar de un despliegue dejado para luego (Options.Later).
type partyCheck struct{ env uuid.UUID }

// Party dice si actor es parte de lo que la fila le pide aprobar, que entonces no se le ofrece. Solo hace falta con
// Options.Later; en lo demás contesta que no. Ante un error al juzgar un cambio retenido, dice que sí.
func (s Service) Party(ctx context.Context, actor authz.Actor, p store.Project, it Item) (bool, error) {
	switch {
	case it.held != nil:
		rule := approvals.Service{Q: s.Q, Authz: s.Authz, JD: s.JD}
		ctx = jigd.WithTrunk(ctx, it.held.Trunk)
		st, err := rule.Standing(ctx, p, actor, it.held.Approval)
		if err != nil || !st.Own {
			return err != nil, nil
		}
		x, err := rule.ZoneException(ctx, p, actor, it.held.Approval) // quien solo sugirió y no tiene a nadie más, decide
		return err != nil || !x.Allowed, nil
	case it.party != nil:
		return deployments.WroteIncoming(ctx, s.Q, p, it.party.env, it.Tx, actor)
	}
	return false, nil
}

// jigAtOnce son las preguntas a jig que van a la vez.
const jigAtOnce = 8

type answer[T any] struct {
	p   store.Project
	v   T
	err error
}

// askAll hace ask por cada proyecto, varios a la vez, y contesta en el orden de projects.
func askAll[T any](projects []store.Project, ask func(store.Project) (T, error)) []answer[T] {
	out := make([]answer[T], len(projects))
	free := make(chan struct{}, jigAtOnce)
	var wg sync.WaitGroup
	for i, p := range projects {
		wg.Add(1)
		free <- struct{}{}
		go func() {
			defer func() { <-free; wg.Done() }()
			v, err := ask(p)
			out[i] = answer[T]{p, v, err}
		}()
	}
	wg.Wait()
	return out
}

// openIncident es un incidente abierto que dijo jig.
type openIncident struct {
	project uuid.UUID
	in      *jigd.Incident
}

// incidents añade de los incidentes abiertos los que nadie tiene, los que quien tomó dejó de dar señales y los tuyos.
func (w *waiting) incidents(open []openIncident) error {
	if len(open) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(open))
	for i, o := range open {
		ids[i] = o.project
	}
	owners, err := w.Q.ListIncidentOwnersIn(w.ctx, ids)
	if err != nil {
		return err
	}
	for _, o := range open {
		in := o.in
		// Solo la toma del principal que sigue dando señales: los troncos de versión numeran sus incidentes aparte.
		i := slices.IndexFunc(owners, func(x store.IncidentOwner) bool {
			return x.ProjectID == o.project && x.IncidentID == in.ID && x.Trunk == "" && !incidentes.Caducada(x.RenewedAt.Time, time.Now())
		})
		mine := i >= 0 && owners[i].UserID == w.actor.ID
		if i >= 0 && !mine {
			continue
		}
		it := Item{Kind: KindIncident, Project: o.project, Number: int(in.ID), ID: "incidente", Title: enclaro.RazonDeIncidenteTexto(in.Reason).T(w.ctx), Path: "/incidentes/" + strconv.FormatInt(in.ID, 10),
			Detail: &Detail{Suspects: in.Suspects, Mine: mine}}
		if in.OpenedMs > 0 {
			it.Since = time.UnixMilli(in.OpenedMs)
		}
		w.add(it)
	}
	return nil
}
