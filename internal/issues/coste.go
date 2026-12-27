package issues

// Cuánto costó un issue o un plan (docs/diseno/COLA-DE-AGENTES.md, «Cuánto costó»): tomas de la cola, relevos, cambios que
// entraron y que se revirtieron, tiempo de la cola al tronco y tokens declarados. No estima ni reparte nada: un cambio es de un
// issue si dice arreglarlo o si su tarea de jig lo nombra, y su gasto es el que se envió con ese @N. Lo que no se puede saber
// se dice (Cost.Unknown). Todo es de los miembros del proyecto, como el gasto: comprobarlo es de quien llama.

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	costMaxRows = 5000 // de cada lectura
	// CostTopRows son los issues de la lista de los más caros de un periodo.
	CostTopRows = 10
)

// IssueCost es lo que consta de un issue, o la suma de varios.
type IssueCost struct {
	Number int
	Title  string
	Open   bool

	// Takes son las veces que se tomó de la cola: las que lo terminaron (Finished), los intentos sin éxito (Failed), los
	// relevos (Relays), las que retiró una persona (Removed) y la de ahora, si la hay.
	Takes, Finished, Failed, Relays, Removed int
	Holders                                  []string // quién lo tiene ahora
	Agents                                   []string // los nombres con que se tomó, por orden alfabético

	Changes, Reverted int // cambios suyos que entraron y, de esos, los revertidos
	Shared            int // de Changes, los que también son de issues de fuera de la suma
	WithoutSpend      int // de Changes de este proyecto, los que no tienen gasto declarado
	Elsewhere         int // de Changes, los de otro proyecto: su gasto no se suma
	Mentions          int // cambios que solo lo nombran: no cuentan
	Tokens            int64

	QueuedAt  time.Time // la primera vez que consta en la cola; cero: no consta
	EnteredAt time.Time // el último cambio en pie; cero: no ha entrado
}

// QueueToLand es lo que pasó desde que se puso en la cola hasta que entró; falso si no consta alguna de las dos horas.
func (c IssueCost) QueueToLand() (time.Duration, bool) {
	if c.QueuedAt.IsZero() || c.EnteredAt.IsZero() || c.EnteredAt.Before(c.QueuedAt) {
		return 0, false
	}
	return c.EnteredAt.Sub(c.QueuedAt), true
}

// Empty dice que no consta nada que haya costado.
func (c IssueCost) Empty() bool {
	return c.Takes == 0 && c.Changes == 0 && c.Tokens == 0 && c.QueuedAt.IsZero()
}

// Cost es el coste de un issue y, si tiene sub-issues (un plan), el de cada uno y el de todo junto, con cada cambio una vez.
type Cost struct {
	Issue         IssueCost
	Tasks         []IssueCost // sus sub-issues de este proyecto, de todos los niveles
	Total         IssueCost
	OtherProjects int  // sub-issues de otros proyectos: no se suman
	Truncated     bool // había más de lo que se lee: las cuentas se quedan cortas
}

// Unknown dice qué parte del coste no se puede saber. Vale lo mismo en la web, la API, MCP y jh.
func (c Cost) Unknown() []string { return c.UnknownIn(textos.IssuesEEspanol()) }

// UnknownIn es Unknown en el idioma de ctx.
func (c Cost) UnknownIn(ctx context.Context) []string {
	t := c.Total
	out := []string{textos.IssuesECosteSoloCambios.T(ctx), textos.IssuesECosteNoConsta.T(ctx)}
	add := func(n int, said idioma.Plural) {
		if n > 0 {
			out = append(out, said.T(ctx, n))
		}
	}
	add(t.WithoutSpend, textos.IssuesECosteSinGasto)
	add(t.Shared, textos.IssuesECosteCompartido)
	add(t.Elsewhere, textos.IssuesECosteFuera)
	add(t.Mentions, textos.IssuesECosteNombra)
	add(c.OtherProjects, textos.IssuesECosteSubFuera)
	if t.Takes > 0 || !t.QueuedAt.IsZero() {
		out = append(out, textos.IssuesECosteToma.T(ctx))
	}
	if t.QueuedAt.IsZero() && !t.EnteredAt.IsZero() {
		out = append(out, textos.IssuesECosteSinCola.T(ctx))
	}
	if c.Truncated {
		out = append(out, textos.IssuesECosteRecortado.T(ctx))
	}
	return out
}

// landClaims dice si el enlace es de un cambio que dice arreglar el issue, lo cerrara o no.
func landClaims(rel, notClosed string) bool { return rel == "fixes" || notClosed != "" }

// taskNames dice si la tarea de jig de un cambio de este proyecto nombra su issue #number (`jig start "arregla #12"`).
func taskNames(task string, number int, p conv.Project, old Antes) bool {
	for _, m := range Mentions(task, p.Slug, p.OrgSlug, old) {
		if m.Number == number && m.Project == "" {
			return true
		}
	}
	return false
}

type costChange struct {
	project uuid.UUID
	tx      int64
}

type costLand struct {
	at       time.Time
	reverted bool
	// issues: los números de este proyecto para los que cuenta, con si dice arreglarlos. named: los que solo lo nombran.
	issues map[int]bool
	named  []int
	others int // issues de otros proyectos para los que cuenta
}

type costData struct {
	rows     map[int]store.CostIssuesRow
	attempts map[uuid.UUID][]store.CostAttemptsRow
	done     map[uuid.UUID][]store.CostDoneRow
	queued   map[uuid.UUID]store.CostQueuedRow
	lands    map[costChange]*costLand
	tokens   map[int64]int64 // por @N de este proyecto
	project  uuid.UUID
}

// one es lo que consta de un issue solo.
func (d costData) one(number int) IssueCost {
	r, ok := d.rows[number]
	if !ok {
		return IssueCost{Number: number}
	}
	c := IssueCost{Number: number, Title: r.Title, Open: r.State == "open"}
	queuedAt := func(at pgtype.Timestamptz) {
		if at.Valid && (c.QueuedAt.IsZero() || at.Time.Before(c.QueuedAt)) {
			c.QueuedAt = at.Time
		}
	}
	for _, a := range d.attempts[r.ID] {
		c.Takes++
		c.Agents = append(c.Agents, a.Agent)
		switch {
		case a.Relay:
			c.Relays++
		case a.Outcome == AttemptRemoved:
			c.Removed++
		default:
			c.Failed++
		}
	}
	for _, x := range d.done[r.ID] {
		c.Takes++
		c.Finished++
		c.Agents = append(c.Agents, x.Holder)
		queuedAt(x.AddedAt)
	}
	if q, in := d.queued[r.ID]; in {
		queuedAt(q.AddedAt)
		if q.Holder != "" {
			c.Takes++
			c.Agents = append(c.Agents, q.Holder)
			c.Holders = []string{q.Holder}
		}
	}
	c.Agents = agentNames(c.Agents)
	// Cerrado como resuelto, un cambio que solo lo tenía en su tarea es el que entró; abierto, hace falta que diga arreglarlo.
	resolved := !c.Open && r.CloseReason != nil && *r.CloseReason == Resolved
	for _, l := range d.lands {
		claims, counted := l.issues[number]
		if counted && !l.reverted && (claims || resolved) && l.at.After(c.EnteredAt) {
			c.EnteredAt = l.at
		}
	}
	d.changes(&c, []int{number})
	return c
}

// changes pone en c los cambios y el gasto de esos issues juntos: cada cambio una vez.
func (d costData) changes(c *IssueCost, numbers []int) {
	in := make(map[int]bool, len(numbers))
	for _, n := range numbers {
		in[n] = true
	}
	for k, l := range d.lands {
		mine, outside := false, l.others > 0
		for n := range l.issues {
			if in[n] {
				mine = true
			} else {
				outside = true
			}
		}
		if !mine {
			if slices.ContainsFunc(l.named, func(n int) bool { return in[n] }) {
				c.Mentions++
			}
			continue
		}
		c.Changes++
		if l.reverted {
			c.Reverted++
		}
		if outside {
			c.Shared++
		}
		if k.project != d.project {
			c.Elsewhere++
			continue
		}
		if n := d.tokens[k.tx]; n > 0 {
			c.Tokens += n
		} else {
			c.WithoutSpend++
		}
	}
}

// sum es el total de un issue y sus tareas.
func (d costData) sum(root IssueCost, tasks []IssueCost) IssueCost {
	all := append([]IssueCost{root}, tasks...)
	out := IssueCost{Number: root.Number, Title: root.Title, Open: root.Open}
	numbers := make([]int, 0, len(all))
	unfinished := false
	for _, x := range all {
		numbers = append(numbers, x.Number)
		out.Takes += x.Takes
		out.Finished += x.Finished
		out.Failed += x.Failed
		out.Relays += x.Relays
		out.Removed += x.Removed
		out.Holders = append(out.Holders, x.Holders...)
		out.Agents = append(out.Agents, x.Agents...)
		if !x.QueuedAt.IsZero() && (out.QueuedAt.IsZero() || x.QueuedAt.Before(out.QueuedAt)) {
			out.QueuedAt = x.QueuedAt
		}
		if x.EnteredAt.After(out.EnteredAt) {
			out.EnteredAt = x.EnteredAt
		}
		unfinished = unfinished || x.Open && !x.QueuedAt.IsZero() && x.EnteredAt.IsZero()
	}
	if unfinished { // un plan con algo de la cola sin entrar no ha entrado
		out.EnteredAt = time.Time{}
	}
	out.Holders, out.Agents = agentNames(out.Holders), agentNames(out.Agents)
	d.changes(&out, numbers)
	return out
}

// agentNames ordena los nombres y quita vacíos y repetidos (sin mirar mayúsculas).
func agentNames(in []string) []string {
	out := slices.DeleteFunc(slices.Clone(in), func(s string) bool { return s == "" })
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
	})
	return slices.CompactFunc(out, strings.EqualFold)
}

// Cost es lo que costó el issue #number y, si tiene sub-issues, su plan.
func (s *Service) Cost(ctx context.Context, p conv.Project, number int) (Cost, error) {
	if err := s.expireQueue(ctx, p); err != nil {
		return Cost{}, err
	}
	tree, err := s.Tree(ctx, p, number)
	if err != nil {
		return Cost{}, err
	}
	return s.CostOf(ctx, p, number, tree)
}

// CostOf es Cost para quien ya tiene el árbol del issue (vacío si no cuelga nada de él) y ya devolvió a la cola lo caducado.
func (s *Service) CostOf(ctx context.Context, p conv.Project, number int, tree Tree) (Cost, error) {
	var out Cost
	out.Truncated = tree.More
	var tasks []int
	for _, n := range tree.Flat() {
		if n.Project != "" {
			out.OtherProjects++
			continue
		}
		tasks = append(tasks, n.Number)
	}
	numbers := []int32{int32(number)}
	for _, n := range tasks {
		numbers = append(numbers, int32(n))
	}

	d := costData{project: p.ID, rows: map[int]store.CostIssuesRow{}, attempts: map[uuid.UUID][]store.CostAttemptsRow{},
		done: map[uuid.UUID][]store.CostDoneRow{}, queued: map[uuid.UUID]store.CostQueuedRow{}, lands: map[costChange]*costLand{}, tokens: map[int64]int64{}}
	// Dos cadenas que no dependen una de otra: lo de los issues de la cuenta y lo de sus lands.
	var attempts []store.CostAttemptsRow
	var done []store.CostDoneRow
	var links []store.CostLinksRow
	var old Antes
	if err := db.Juntas(ctx,
		func(ctx context.Context) error {
			rows, err := s.q.CostIssues(ctx, store.CostIssuesParams{ProjectID: p.ID, Numbers: numbers})
			if err != nil {
				return err
			}
			ids := make([]uuid.UUID, 0, len(rows))
			for _, r := range rows {
				d.rows[int(r.Number)] = r
				ids = append(ids, r.ID)
			}
			var queued []store.CostQueuedRow
			if err := db.Juntas(ctx,
				func(ctx context.Context) (err error) {
					attempts, err = s.q.CostAttempts(ctx, store.CostAttemptsParams{ProjectID: p.ID, IssueIds: ids, MaxRows: costMaxRows})
					return err
				},
				func(ctx context.Context) (err error) {
					done, err = s.q.CostDone(ctx, store.CostDoneParams{ProjectID: p.ID, IssueIds: ids, MaxRows: costMaxRows})
					return err
				},
				func(ctx context.Context) (err error) {
					queued, err = s.q.CostQueued(ctx, store.CostQueuedParams{ProjectID: p.ID, IssueIds: ids})
					return err
				},
			); err != nil {
				return err
			}
			for _, x := range queued {
				d.queued[x.IssueID] = x
			}
			return nil
		},
		func(ctx context.Context) (err error) {
			if links, err = s.q.CostLinks(ctx, store.CostLinksParams{ProjectID: p.ID, Numbers: numbers, MaxRows: costMaxRows}); err != nil {
				return err
			}
			texts := make([]string, len(links))
			for k, l := range links {
				texts[k] = l.Task
			}
			old, err = s.formerNames(ctx, p, texts...)
			return err
		},
	); err != nil {
		return out, err
	}
	for _, a := range attempts {
		d.attempts[a.IssueID] = append(d.attempts[a.IssueID], a)
	}
	for _, x := range done {
		d.done[x.IssueID] = append(d.done[x.IssueID], x)
	}
	var txs []int64
	for _, l := range links {
		k := costChange{l.ProjectID, l.Tx}
		land := d.lands[k]
		if land == nil {
			land = &costLand{at: l.LandedAt.Time, reverted: l.Reverted, issues: map[int]bool{}}
			d.lands[k] = land
			if l.ProjectID == p.ID {
				txs = append(txs, l.Tx)
			}
		}
		n, claims := int(l.IssueNumber), landClaims(l.Rel, l.NotClosed)
		switch {
		case l.IssueProjectID != p.ID:
			if claims {
				land.others++
			}
		case claims || l.ProjectID == p.ID && taskNames(l.Task, n, p, old):
			land.issues[n] = claims
		case l.ProjectID == p.ID:
			land.named = append(land.named, n)
		}
	}
	spend, err := s.q.CostSpend(ctx, store.CostSpendParams{ProjectID: p.ID, Txs: txs})
	if err != nil {
		return out, err
	}
	for _, x := range spend {
		d.tokens[x.ChangeTx] = x.Tokens
	}

	out.Truncated = out.Truncated || len(attempts) == costMaxRows || len(done) == costMaxRows || len(links) == costMaxRows
	out.Issue = d.one(number)
	for _, n := range tasks {
		out.Tasks = append(out.Tasks, d.one(n))
	}
	out.Total = d.sum(out.Issue, out.Tasks)
	return out, nil
}

// CostRow es un issue en la lista de los más caros.
type CostRow struct {
	Number            int
	Title             string
	Open              bool
	Tokens            int64
	Changes, Reverted int // de sus cambios con gasto en el periodo
	Shared            int // de Changes, los que también son de otro issue
	Failed, Relays    int // de la cola, desde siempre
}

// CostTop son los issues con más gasto declarado en un periodo y cuánto de ese gasto no se puede atribuir a ninguno.
type CostTop struct {
	Rows                 []CostRow
	Declared, Attributed int64 // todo lo declarado en el periodo y lo que cae en algún issue
	Truncated            bool
}

// Unattributed es lo declarado que no cae en ningún issue: sin @N, o con uno que no enlaza ninguno.
func (t CostTop) Unattributed() int64 { return max(t.Declared-t.Attributed, 0) }

// TopCosts son los issues más caros de los últimos days días.
func (s *Service) TopCosts(ctx context.Context, p conv.Project, days int) (CostTop, error) {
	var out CostTop
	// Hasta pasado mañana: el día lo pone la máquina de quien envía, en su hora.
	now := s.Now().UTC()
	since := pgtype.Date{Time: now.AddDate(0, 0, 1-days), Valid: true}
	until := pgtype.Date{Time: now.AddDate(0, 0, 2), Valid: true}
	total, err := s.q.TokenUsageTotals(ctx, store.TokenUsageTotalsParams{ProjectID: p.ID, Since: since, Until: until})
	if err != nil {
		return out, err
	}
	out.Declared = total.InputTokens + total.OutputTokens + total.CacheReadTokens + total.CacheWriteTokens
	links, err := s.q.CostSpentLinks(ctx, store.CostSpentLinksParams{ProjectID: p.ID, Since: since, Until: until, MaxRows: costMaxRows})
	if err != nil {
		return out, err
	}
	out.Truncated = len(links) == costMaxRows
	texts := make([]string, len(links))
	for k, l := range links {
		texts[k] = l.Task
	}
	old, err := s.formerNames(ctx, p, texts...)
	if err != nil {
		return out, err
	}
	counted := links[:0]
	of := map[int64]int{} // cuántos issues cuentan cada @N
	for _, l := range links {
		if !landClaims(l.Rel, l.NotClosed) && !taskNames(l.Task, int(l.IssueNumber), p, old) {
			continue
		}
		if of[l.Tx] == 0 {
			out.Attributed += l.Tokens
		}
		of[l.Tx]++
		counted = append(counted, l)
	}
	byNumber := map[int]*CostRow{}
	for _, l := range counted {
		n := int(l.IssueNumber)
		r := byNumber[n]
		if r == nil {
			r = &CostRow{Number: n}
			byNumber[n] = r
		}
		r.Tokens += l.Tokens
		r.Changes++
		if l.Reverted {
			r.Reverted++
		}
		if of[l.Tx] > 1 {
			r.Shared++
		}
	}
	for _, r := range byNumber {
		out.Rows = append(out.Rows, *r)
	}
	slices.SortFunc(out.Rows, func(a, b CostRow) int {
		return cmp.Or(cmp.Compare(b.Tokens, a.Tokens), cmp.Compare(a.Number, b.Number))
	})
	out.Rows = out.Rows[:min(len(out.Rows), CostTopRows)]
	if len(out.Rows) == 0 {
		return out, nil
	}
	numbers := make([]int32, len(out.Rows))
	for k, r := range out.Rows {
		numbers[k] = int32(r.Number)
	}
	rows, err := s.q.CostIssues(ctx, store.CostIssuesParams{ProjectID: p.ID, Numbers: numbers})
	if err != nil {
		return out, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	numberOf := map[uuid.UUID]int{}
	at := map[int]int{}
	for k, r := range out.Rows {
		at[r.Number] = k
	}
	for _, i := range rows {
		k := at[int(i.Number)]
		out.Rows[k].Title, out.Rows[k].Open = i.Title, i.State == "open"
		ids = append(ids, i.ID)
		numberOf[i.ID] = k
	}
	attempts, err := s.q.CostAttempts(ctx, store.CostAttemptsParams{ProjectID: p.ID, IssueIds: ids, MaxRows: costMaxRows})
	if err != nil {
		return out, err
	}
	for _, a := range attempts {
		r := &out.Rows[numberOf[a.IssueID]]
		switch {
		case a.Relay:
			r.Relays++
		case a.Outcome != AttemptRemoved:
			r.Failed++
		}
	}
	return out, nil
}
