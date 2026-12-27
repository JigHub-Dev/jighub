package review

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Errores de la norma «el visto bueno lo da otra persona».
var (
	ErrOwnChange     = idioma.NuevoError(textos.ProyectoBaseBCambioPropio)
	ErrPartyReviewer = idioma.NuevoError(textos.ProyectoBaseBRevisorConParte)
)

// OwnChange dice si el @N es de actor, con la norma de las aprobaciones (approvals.OwnLanded). Si actor es un agente, también lo es
// lo de quien responde por él y lo de quien le dio una credencial que sigue viva. Add la aplica por todos los caminos (web, API y
// MCP); la web la pregunta además para no ofrecer el botón. De un nombre sin cuenta cuentan él, su sesión y la cuenta vinculada.
func (s *Service) OwnChange(ctx context.Context, p conv.Project, tx uint64, actor conv.Actor) (bool, error) {
	landed, err := landedOf(ctx, s.q, p, tx)
	if err != nil {
		return false, err
	}
	var who []authz.Actor
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { who, err = actorsOf(ctx, s.q, p, actor, time.Now()); return err },
		func(ctx context.Context) error {
			if q, ok := s.q.(*memoQ); ok { // sin memoria, leer antes sería leer dos veces
				adelantar(ctx, q, p, landed)
			}
			return nil
		},
	); err != nil {
		return false, err
	}
	return anyOwn(ctx, s.q, p, landed, who)
}

// Parties dice quiénes de people (lo que da Candidates) no pueden dar el visto bueno a @tx (clave: el nombre en minúsculas): no se
// les pide revisión. Usa lo que la lista ya trae y pregunta de una vez quién lanzó a los agentes y a qué cuenta está vinculado
// cada carril: las lecturas no crecen con las personas de la organización ni con los nombres que han trabajado en el proyecto.
func (s *Service) Parties(ctx context.Context, p conv.Project, tx uint64, people []Person) (map[string]bool, error) {
	q := s.memoized()
	landed, err := landedOf(ctx, q, p, tx)
	if err != nil {
		return nil, err
	}
	var agents []uuid.UUID
	var names []string
	for _, c := range people {
		if c.Kind == "agent" && c.UserID != nil {
			agents = append(agents, *c.UserID)
		}
		if c.UserID == nil {
			names = append(names, c.Name)
		}
	}
	read, err := s.readNames(ctx, q, p, landed, agents, names)
	if err != nil {
		return nil, err
	}
	return partiesAmong(ctx, q, p, landed, people, read)
}

// Askable es Candidates y, de esa lista, Parties, con roster ya leído: lo que no depende de otra lectura va en la misma ida.
// party es nil si @tx todavía no está indexado (entonces tampoco se puede pedir).
func (s *Service) Askable(ctx context.Context, p conv.Project, tx uint64, roster Roster) (people []Person, party map[string]bool, err error) {
	q := s.memoized()
	landed, errLanded := landedOf(ctx, q, p, tx)
	if errLanded != nil && !errors.Is(errLanded, ErrNoLand) {
		return nil, nil, errLanded
	}
	read, err := s.readNames(ctx, q, p, landed, roster.agents(), roster.names)
	if err != nil {
		return nil, nil, err
	}
	people = roster.people(read.former)
	if errLanded != nil {
		return people, nil, nil
	}
	party, err = partiesAmong(ctx, q, p, landed, people, read)
	return people, party, err
}

func (s *Service) memoized() *memoQ {
	if q, ok := s.q.(*memoQ); ok {
		return q
	}
	return newMemoQ(s.q)
}

// namesRead es lo que se lee de una vez de los nombres de un cambio y de quienes podrían revisarlo.
type namesRead struct {
	launchers map[uuid.UUID][]authz.Actor
	linked    []uuid.UUID // las cuentas vinculadas a alguno de los nombres
	former    []store.UsersByFormerHandlesRow
}

func (s *Service) readNames(ctx context.Context, q *memoQ, p conv.Project, landed approvals.Landed, agents []uuid.UUID, names []string) (namesRead, error) {
	out := namesRead{launchers: map[uuid.UUID][]authz.Actor{}}
	names = append([]string{landed.Agent, landed.Human}, names...)
	err := db.Juntas(ctx,
		func(ctx context.Context) error {
			if len(agents) == 0 {
				return nil
			}
			rows, err := s.q.ListLiveBackersOfAgents(ctx, agents)
			for _, r := range rows {
				out.launchers[r.AgentID] = append(out.launchers[r.AgentID], authz.Actor{ID: r.ID, Handle: r.Handle})
			}
			return err
		},
		func(ctx context.Context) (err error) {
			out.linked, err = q.recordarVinculos(ctx, p.OrgID, names)
			return err
		},
		func(ctx context.Context) (err error) { out.former, err = q.cuentas(ctx, names); return err },
		func(ctx context.Context) error { adelantar(ctx, q, p, landed); return nil },
	)
	return out, err
}

// adelantar lee junto lo que la norma pregunta del cambio; se queda recordado y de ello contesta después. Lo que falle aquí se
// vuelve a ver, con su error, donde se use.
func adelantar(ctx context.Context, q *memoQ, p conv.Project, landed approvals.Landed) {
	if landed.Tx != 0 {
		(&approvals.Service{Q: q}).ReadAhead(ctx, store.Project{ID: p.ID, OrgID: p.OrgID}, landed)
	}
}

// adelantarCuentas hace lo mismo con lo que depende de las cuentas de quien escribió: desde cuándo se usa su nombre aquí, qué
// lo respalda y quién lanzó a ese agente.
func adelantarCuentas(ctx context.Context, q *memoQ, p conv.Project, landed approvals.Landed, linked []uuid.UUID) []func(context.Context) error {
	var reads []func(context.Context) error
	for _, id := range linked {
		reads = append(reads, func(ctx context.Context) error { _, _ = q.GetUser(ctx, id); return nil })
	}
	at := time.UnixMilli(landed.LandedMs)
	for i, name := range []string{landed.Agent, landed.Human} {
		if name == "" || i == 1 && name == landed.Agent {
			continue
		}
		live := approvals.Span{}
		if i == 0 && landed.LandedMs > 0 {
			live = approvals.SpanOf(landed.LandedMs, landed.LandedMs)
		}
		reads = append(reads, func(ctx context.Context) error {
			root, _, _ := strings.Cut(name, "/")
			u, err := antes.User(ctx, q, name)
			if errors.Is(err, pgx.ErrNoRows) && root != name {
				u, err = antes.User(ctx, q, root)
			}
			if err != nil || landed.LandedMs <= 0 {
				return nil
			}
			if ok, err := autoria.DelCarril(ctx, q, p.OrgID, p.ID, name, u, at); err == nil && ok && u.Kind == "agent" {
				_, _ = q.ListAgentLaunchers(ctx, store.ListAgentLaunchersParams{Agent: u.ID, Since: live.From, Until: live.To})
			}
			return nil
		})
	}
	return reads
}

func partiesAmong(ctx context.Context, q *memoQ, p conv.Project, landed approvals.Landed, people []Person, read namesRead) (map[string]bool, error) {
	now := time.Now() // el mismo para todos: con uno por carril, las credenciales del agente vinculado se volverían a pedir
	if len(people) > 0 {
		// Lo que se lee depende de los nombres del cambio y no de por quién se pregunta: tras esto los demás casi no consultan.
		if err := db.Juntas(ctx, adelantarCuentas(ctx, q, p, landed, read.linked)...); err != nil {
			return nil, err
		}
	}
	out := map[string]bool{}
	for _, c := range people {
		var who []authz.Actor
		if c.UserID == nil { // un carril sin cuenta: puede tener un vínculo
			var err error
			if who, err = actorsOf(ctx, q, p, c.actor(), now); err != nil {
				return nil, err
			}
		} else {
			who = append(who, authz.Actor{ID: *c.UserID, Handle: c.Name})
			if c.ResponsibleID != nil {
				who = append(who, authz.Actor{ID: *c.ResponsibleID, Handle: c.Responsible})
			}
			who = append(who, read.launchers[*c.UserID]...)
		}
		own, err := anyOwn(ctx, q, p, landed, who)
		if err != nil {
			return nil, err
		}
		if own {
			out[strings.ToLower(c.Name)] = true
		}
	}
	return out, nil
}

func (p Person) actor() conv.Actor { return conv.Actor{Kind: p.Kind, UserID: p.UserID, Name: p.Name} }

// landedOf es lo que hace falta del @N para saber de quién es.
func landedOf(ctx context.Context, q store.Querier, p conv.Project, tx uint64) (approvals.Landed, error) {
	rec, err := q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)})
	if errors.Is(err, pgx.ErrNoRows) {
		return approvals.Landed{}, ErrNoLand
	} else if err != nil {
		return approvals.Landed{}, err
	}
	human := ""
	if rec.Human != nil {
		human = *rec.Human
	}
	return approvals.Landed{Tx: tx, Agent: rec.Agent, Human: human, Motive: rec.Motive, LandedMs: rec.LandedAt.Time.UnixMilli()}, nil
}

// anyOwn dice si el cambio es de alguien de who. Ante la duda (un error), no se da el visto bueno.
func anyOwn(ctx context.Context, q store.Querier, p conv.Project, landed approvals.Landed, who []authz.Actor) (bool, error) {
	rule := &approvals.Service{Q: q}
	for _, w := range who {
		own, err := rule.OwnLanded(ctx, store.Project{ID: p.ID, OrgID: p.OrgID}, w, landed)
		if err != nil || own {
			return own, err
		}
	}
	return false, nil
}

// actorsOf son las personas y agentes por los que actor es parte: él y, si es un agente, quien responde por él y quien le dio una
// credencial que sigue viva en at. De un nombre sin cuenta cuentan él, su sesión y la cuenta vinculada.
func actorsOf(ctx context.Context, q store.Querier, p conv.Project, actor conv.Actor, at time.Time) ([]authz.Actor, error) {
	var err error
	var who []authz.Actor
	account := actor.UserID
	if account == nil {
		who = append(who, authz.Actor{Handle: actor.Name})
		if root, _, sub := strings.Cut(actor.Name, "/"); sub {
			who = append(who, authz.Actor{Handle: root})
		}
		if account, err = autoria.CuentaDeNombre(ctx, q, p.OrgID, actor.Name, ""); err != nil {
			return nil, err
		}
	}
	if account != nil {
		u, err := q.GetUser(ctx, *account)
		if err != nil {
			return nil, err
		}
		who = append(who, authz.ActorOf(u))
		if u.Kind == "agent" {
			live := approvals.SpanOf(at.UnixMilli(), at.UnixMilli())
			ids, err := q.ListAgentLaunchers(ctx, store.ListAgentLaunchersParams{Agent: u.ID, Since: live.From, Until: live.To})
			if err != nil {
				return nil, err
			}
			if u.ResponsibleUserID != nil {
				ids = append(ids, *u.ResponsibleUserID)
			}
			for _, id := range ids {
				person, err := q.GetUser(ctx, id)
				if errors.Is(err, pgx.ErrNoRows) {
					continue
				} else if err != nil {
					return nil, err
				}
				who = append(who, authz.ActorOf(person))
			}
		}
	}
	return who, nil
}
