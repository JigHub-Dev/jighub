// Package esperapormi es la única lista de «lo que espera por mí»: lo que está repartido entre Avisos, Me toca revisar,
// Preguntas y los avisos que piden algo, una vez cada cosa, con lo que tiene a alguien parado primero y con lo que se puede
// contestar. No tiene reglas propias de quién ve ni puede qué: las filas son las de internal/porrevisar y cada respuesta es una
// ruta que ya existe, con sus permisos, confirmaciones y auditoría.
package esperapormi

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// PageSize y MaxPageSize son las cosas por página, sin pedir nada y como mucho.
	PageSize    = 50
	MaxPageSize = 200
	// rows son las filas que se traen de cada fuente: hasta ahí las cuentas son exactas.
	rows = 1000
	// projects acota las fuentes que cuestan varias consultas por proyecto (porrevisar.Options.Projects).
	projects = 10
)

// Service junta con las mismas piezas que la cola de revisión. Con Cache, la cuenta de Summary se guarda un rato.
type Service struct {
	porrevisar.Service
	Cache *Cache
}

// Pedido es a qué pedido pertenece una cosa (issues.RequestsOf): el de un issue (Number) o uno automático (Change, su primer
// @N). Org y Project son los del pedido, que puede no ser el proyecto de la cosa.
type Pedido struct {
	Org, Project string
	Number       int
	Change       uint64
	Title        string
}

// Thing es una cosa que espera por quien pregunta.
type Thing struct {
	// Ref la identifica mientras espere: tipo de sujeto, proyecto y clave.
	Ref  string
	Kind string
	// Org y Project van vacíos en lo que es de la cuenta (un agente frenado).
	Org, Project string
	Ask          string
	Pedido       *Pedido
	// Since, cero cuando no consta.
	Since time.Time
	// Otherwise es qué pasa si no se contesta.
	Otherwise string
	// Stopped dice que alguien o algo está parado hasta que se conteste.
	Stopped bool
	// Path es su página, desde la raíz del sitio.
	Path    string
	Answers []Answer
	// SnoozedUntil es hasta cuándo la dejaste para después; cero en lo que no está pospuesto.
	SnoozedUntil time.Time
}

// List es una página de lo que espera.
type List struct {
	Items []Thing
	// Total y Stopped cuentan todo lo que espera, no solo esta página; Counts, por tipo.
	Total, Stopped int
	Counts         map[string]int
	// Next es desde dónde pedir la página siguiente; 0 si no quedan. Left, cuántas quedan detrás de esta.
	Next, Left int
	// Truncated: alguna fuente llegó a su tope y hay más de lo que cuentan Total y Counts.
	Truncated bool
	// Incomplete: jig no contestó por algún proyecto.
	Incomplete bool
	// Skipped son los proyectos con cola que no se miraron esta vez.
	Skipped int
	// Snoozed son las dejadas para después; SnoozedStopped, las de ellas con alguien parado. Solo entran en Total y en Items
	// cuando se piden esas (Request.Snoozed).
	Snoozed, SnoozedStopped int
	SnoozedItems            []Thing // Request.WithSnoozed
}

// Request es qué parte de la lista se quiere.
type Request struct {
	From, Limit int
	// Project acota a un proyecto de los visibles; lo que es de la cuenta queda fuera.
	Project uuid.UUID
	// Kind deja un solo tipo. Counts sigue contando todos.
	Kind string
	// Snoozed pide las dejadas para después, en vez de las demás.
	Snoozed bool
	// WithSnoozed trae además, en List.SnoozedItems, hasta tantas de las dejadas: sin juntar todo otra vez.
	WithSnoozed int
}

type entry struct {
	it      porrevisar.Item
	stopped bool
	until   time.Time
}

// set es lo que hay, una vez cada cosa y en orden, con lo pospuesto aparte.
type set struct {
	live, snoozed         []entry
	byID                  map[uuid.UUID]store.Project
	truncated, incomplete bool
	skipped               int
}

// batched es s con los permisos de actor sobre esos proyectos leídos de una vez.
func (s Service) batched(ctx context.Context, actor authz.Actor, visible []store.Project) (Service, error) {
	if s.Authz == nil || len(visible) == 0 {
		return s, nil
	}
	batch, err := s.Authz.Tanda(ctx, actor.ID, visible)
	if err != nil {
		return s, err
	}
	s.Authz = batch
	return s, nil
}

func (s Service) gather(ctx context.Context, actor authz.Actor, visible []store.Project, only uuid.UUID) (set, error) {
	out := set{byID: map[uuid.UUID]store.Project{}}
	if only != uuid.Nil {
		visible = slices.DeleteFunc(slices.Clone(visible), func(p store.Project) bool { return p.ID != only })
		if len(visible) == 0 {
			return out, nil
		}
	}
	for _, p := range visible {
		out.byID[p.ID] = p
	}
	// Lo de la cola, lo de fuera y lo propio no dependen entre sí: van juntos.
	var (
		got          porrevisar.Collected
		mine         []porrevisar.Item
		outside, own []porrevisar.Item
		cut          bool
		later        []store.ListWaitingSnoozesRow
	)
	err := db.Juntas(ctx,
		func(ctx context.Context) (err error) {
			got, err = s.Collect(ctx, actor, visible, porrevisar.Options{Free: true, Incidents: true, Rows: rows, Projects: projects, Later: true})
			return
		},
		func(ctx context.Context) (err error) { outside, cut, err = s.outside(ctx, actor, out.byID); return },
		func(ctx context.Context) (err error) { mine, err = s.mine(ctx, actor, out.byID); return },
		func(ctx context.Context) (err error) {
			own, err = s.own(ctx, actor, out.byID, only == uuid.Nil)
			return
		},
		func(ctx context.Context) (err error) {
			if actor.IsHuman() {
				later, err = s.Q.ListWaitingSnoozes(ctx, actor.ID)
			}
			return
		})
	if err != nil {
		return out, err
	}
	out.truncated, out.incomplete, out.skipped = got.Truncated || cut, got.Incomplete, got.Skipped
	items, err := s.once(ctx, actor, out.byID, got.Items)
	if err != nil {
		return out, err
	}
	items = append(append(withOutside(items, outside), own...), mine...)
	if only != uuid.Nil {
		items = slices.DeleteFunc(items, func(it porrevisar.Item) bool { return it.Project != only })
	}
	list := make([]entry, len(items))
	for i, it := range items {
		list[i] = entry{it: it, stopped: stopped(it)}
	}
	slices.SortStableFunc(list, order)
	out.live, out.snoozed = split(list, later)
	return out, nil
}

// walked es una página ya elegida: las cuentas, sus filas y todo lo que hay.
type walked struct {
	s    Service
	set  set
	list List
	page []entry
	// party son las filas que resultaron ser en parte de quien mira: no se le ofrecen.
	party map[string]bool
}

func (s Service) walk(ctx context.Context, actor authz.Actor, visible []store.Project, req Request) (walked, error) {
	w := walked{s: s, list: List{Items: []Thing{}, Counts: map[string]int{}}, party: map[string]bool{}}
	if actor.IsAnonymous() {
		return w, nil
	}
	s, err := s.batched(ctx, actor, visible)
	if err != nil {
		return w, err
	}
	w.s = s
	if w.set, err = s.gather(ctx, actor, visible, req.Project); err != nil {
		return w, err
	}
	out := &w.list
	out.Truncated, out.Incomplete, out.Skipped = w.set.truncated, w.set.incomplete, w.set.skipped
	list := w.set.live
	if req.Snoozed {
		list = w.set.snoozed
	}
	out.Snoozed = len(w.set.snoozed)
	for _, e := range w.set.snoozed {
		if e.stopped {
			out.SnoozedStopped++
		}
	}
	for _, e := range list {
		out.Counts[e.it.Kind]++
	}
	if req.Kind != "" {
		list = slices.DeleteFunc(slices.Clone(list), func(e entry) bool { return e.it.Kind != req.Kind })
	}
	out.Total = len(list)
	for _, e := range list {
		if e.stopped {
			out.Stopped++
		}
	}

	limit := req.Limit
	if limit <= 0 {
		limit = PageSize
	}
	limit = min(limit, MaxPageSize)
	next := min(max(req.From, 0), len(list))
	for ; next < len(list) && len(w.page) < limit; next++ {
		e := list[next]
		party, err := s.Party(ctx, actor, w.set.byID[e.it.Project], e.it)
		if err != nil {
			return w, err
		}
		if party { // en parte suyo: no se le ofrece, y deja de contar
			w.party[stable(e.it)] = true
			out.Total--
			out.Counts[e.it.Kind]--
			if e.stopped {
				out.Stopped--
			}
			continue
		}
		w.page = append(w.page, e)
	}
	if next < len(list) {
		out.Next, out.Left = next, len(list)-next
	}
	return w, nil
}

// summary es la cuenta de una página sin acotar, con las claves de lo que «Avisos» no tiene que repetir.
func (w walked) summary() Summary {
	l := w.list
	out := Summary{Total: l.Total, Stopped: l.Stopped, Snoozed: l.Snoozed, SnoozedStopped: l.SnoozedStopped, Counts: l.Counts,
		Truncated: l.Truncated, Incomplete: l.Incomplete, covered: map[string]bool{}}
	for _, e := range slices.Concat(w.set.live, w.set.snoozed) {
		if w.party[stable(e.it)] {
			continue
		}
		for _, k := range covers(e.it) {
			out.covered[k] = true
		}
	}
	return out
}

// Waiting es lo que espera por actor entre los proyectos `visible`, que quien llama ya comprobó que puede leer.
func (s Service) Waiting(ctx context.Context, actor authz.Actor, visible []store.Project, req Request) (List, error) {
	w, err := s.walk(ctx, actor, visible, req)
	if err != nil {
		return w.list, err
	}
	out := w.list
	orgs := map[uuid.UUID]string{}
	if out.Items, err = w.s.things(ctx, actor, w.set.byID, orgs, w.page); err != nil {
		return out, err
	}
	if req.WithSnoozed > 0 {
		var later []entry
		for _, e := range w.set.snoozed {
			if len(later) == min(req.WithSnoozed, MaxPageSize) {
				break
			}
			party, err := s.Party(ctx, actor, w.set.byID[e.it.Project], e.it)
			if err != nil {
				return out, err
			}
			if !party {
				later = append(later, e)
			}
		}
		if out.SnoozedItems, err = w.s.things(ctx, actor, w.set.byID, orgs, later); err != nil {
			return out, err
		}
	}
	if req.From <= 0 && req.Project == uuid.Nil && req.Kind == "" && !req.Snoozed && req.Limit >= 0 {
		s.Cache.put(keyOf(actor, visible), w.summary()) // la misma cuenta que se enseña aquí
	}
	return out, nil
}

// things son las filas de page con lo que se enseña de cada una.
func (s Service) things(ctx context.Context, actor authz.Actor, byID map[uuid.UUID]store.Project, orgs map[uuid.UUID]string, page []entry) ([]Thing, error) {
	pedidos, err := s.pedidos(ctx, byID, orgs, page)
	if err != nil {
		return nil, err
	}
	var out []Thing
	for i, e := range page {
		t, err := s.thing(ctx, actor, byID, orgs, e)
		if err != nil {
			return nil, err
		}
		t.Pedido = pedidos[i]
		out = append(out, t)
	}
	return out, nil
}

// once deja una fila por cosa donde dos fuentes hablan de la misma con distinto nombre.
func (s Service) once(ctx context.Context, actor authz.Actor, byID map[uuid.UUID]store.Project, items []porrevisar.Item) ([]porrevisar.Item, error) {
	type issue struct {
		project uuid.UUID
		number  int
	}
	// Un issue de la cola sale por lo que más pesa: agotó sus intentos, pasó su tope o nadie lo toma.
	queue := map[string]int{porrevisar.KindTries: 3, porrevisar.KindCapped: 2, porrevisar.KindNoAgent: 1}
	worst := map[issue]int{}
	proposals := map[issue]bool{}
	held := map[issue]bool{} // cambios que el verificador no revierte solo, por proyecto y @N
	for _, it := range items {
		if w := queue[it.Kind]; w > 0 {
			k := issue{it.Project, it.Number}
			worst[k] = max(worst[k], w)
		}
		if isProposal(it) {
			proposals[issue{it.Project, it.Number}] = true
		}
		if n, ok := heldTx(it); ok {
			held[issue{it.Project, int(n)}] = true
		}
	}
	// Una propuesta cuya unión espera en una zona protegida es la misma cosa que esa aprobación, si la puede decidir.
	merging := map[issue]bool{}
	for _, it := range items {
		if it.Kind != porrevisar.KindApproval {
			continue
		}
		for _, n := range approvals.ProposalsNamed(it.Title) {
			k := issue{it.Project, int(n)}
			if !proposals[k] || merging[k] {
				continue
			}
			party, err := s.Party(ctx, actor, byID[it.Project], it)
			if err != nil {
				return nil, err
			}
			merging[k] = !party
		}
	}
	return slices.DeleteFunc(items, func(it porrevisar.Item) bool {
		k := issue{it.Project, it.Number}
		if w := queue[it.Kind]; w > 0 {
			return w < worst[k]
		}
		if isProposal(it) {
			return merging[k]
		}
		// El incidente de un cambio que hay que decidir ya está en esa fila.
		if it.Kind == porrevisar.KindIncident {
			return slices.ContainsFunc(it.More().Suspects, func(tx uint64) bool { return held[issue{it.Project, int(tx)}] })
		}
		return false
	}), nil
}

func isProposal(it porrevisar.Item) bool {
	switch it.Kind {
	case porrevisar.KindAsked, porrevisar.KindVeto, porrevisar.KindSince, porrevisar.KindFree, KindOutside, KindFix, KindClash, KindFailed:
		return true
	}
	return false
}

// heldTx es el @N de un cambio que el verificador no revierte solo.
func heldTx(it porrevisar.Item) (uint64, bool) {
	rest, ok := strings.CutPrefix(it.ID, "@")
	if !ok || it.Kind != porrevisar.KindHeld {
		return 0, false
	}
	n, err := strconv.ParseUint(rest, 10, 64)
	return n, err == nil
}

// stopped dice si hay alguien o algo parado hasta que se conteste.
func stopped(it porrevisar.Item) bool {
	switch it.Kind {
	case porrevisar.KindQuestion:
		return it.More().Blocked
	case porrevisar.KindFree, porrevisar.KindChange, porrevisar.KindProceeded, porrevisar.KindHelpOffer, porrevisar.KindSuggestion,
		porrevisar.KindReport, KindInvite, KindPurge:
		return false
	}
	return true
}

// order: primero lo que tiene a alguien parado; dentro, lo que lleva más esperando y, sin fecha, al final.
func order(a, b entry) int {
	if a.stopped != b.stopped {
		if a.stopped {
			return -1
		}
		return 1
	}
	if a.it.Since.IsZero() != b.it.Since.IsZero() {
		if a.it.Since.IsZero() {
			return 1
		}
		return -1
	}
	if d := a.it.Since.Compare(b.it.Since); d != 0 {
		return d
	}
	if d := porrevisar.Rank(a.it.Kind) - porrevisar.Rank(b.it.Kind); d != 0 {
		return d
	}
	return strings.Compare(key(a.it), key(b.it))
}

// key distingue dos filas; sirve de final del Ref y de desempate.
func key(it porrevisar.Item) string {
	switch {
	case it.Approval != "":
		return approvals.Subject(it.Trunk, it.Approval)
	case it.Deployment != "":
		return it.Deployment
	case isProposal(it):
		return strconv.Itoa(it.Number)
	case it.Kind == porrevisar.KindChange:
		return strconv.FormatUint(it.Tx, 10)
	case it.Kind == porrevisar.KindIncident:
		return strconv.Itoa(it.Number)
	}
	return it.ID
}

// subject es de qué habla la fila: no cambia aunque cambie el motivo por el que sale.
func subject(it porrevisar.Item) string {
	switch {
	case isProposal(it):
		return "propuesta"
	case it.Kind == porrevisar.KindProceeded:
		return "pregunta"
	case it.Kind == porrevisar.KindTries, it.Kind == porrevisar.KindCapped, it.Kind == porrevisar.KindNoAgent:
		return "cola"
	}
	return it.Kind
}

func (s Service) orgSlug(ctx context.Context, orgs map[uuid.UUID]string, id uuid.UUID) (string, error) {
	if slug, ok := orgs[id]; ok {
		return slug, nil
	}
	org, err := s.Q.GetOrg(ctx, id)
	if err != nil {
		return "", err
	}
	orgs[id] = org.Slug
	return org.Slug, nil
}

func (s Service) thing(ctx context.Context, actor authz.Actor, byID map[uuid.UUID]store.Project, orgs map[uuid.UUID]string, e entry) (Thing, error) {
	it := e.it
	t := Thing{Kind: it.Kind, Since: it.Since, Stopped: e.stopped, SnoozedUntil: e.until}
	p, inProject := byID[it.Project]
	base := ""
	if inProject {
		slug, err := s.orgSlug(ctx, orgs, p.OrgID)
		if err != nil {
			return t, err
		}
		t.Org, t.Project = slug, p.Slug
		base = "/" + slug + "/" + p.Slug
	}
	t.Ref = subject(it) + ":" + t.Org + "/" + t.Project + ":" + key(it)
	t.Path = path(base, it)
	t.Ask, t.Otherwise = words(ctx, it)
	t.Answers = s.answers(ctx, actor, p, t, it)
	return t, nil
}

// path es la página de una fila, con base delante (la de su proyecto).
func path(base string, it porrevisar.Item) string {
	switch {
	case it.Path != "":
		return base + it.Path
	case it.Deployment != "":
		return base + "/entornos/" + it.Environment
	case it.Approval != "":
		return base + "/aprobaciones"
	case it.Tx != 0:
		return base + "/cambio/" + strconv.FormatUint(it.Tx, 10)
	}
	return base + "/propuestas/" + strconv.Itoa(it.Number)
}

// short deja un texto ajeno en una línea corta.
func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	const most = 200
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	return string([]rune(s)[:most-1]) + "…"
}

func day(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") + " UTC" }

// words son qué se pide y qué pasa si no se contesta.
func words(ctx context.Context, it porrevisar.Item) (ask, otherwise string) {
	title, who := short(it.Title), it.Author
	switch it.Kind {
	case KindOutside:
		return textos.EsperaFueraPide.T(ctx, who, it.Number, title), textos.EsperaFueraSi.T(ctx)
	case KindFix:
		return textos.EsperaCorregirPide.T(ctx, who, it.Number, title), textos.EsperaCorregirSi.T(ctx)
	case KindClash:
		return textos.EsperaChocaPide.T(ctx, it.Number, title), textos.EsperaChocaSi.T(ctx)
	case KindFailed:
		return textos.EsperaNoPasaPide.T(ctx, it.Number, title), textos.EsperaNoPasaSi.T(ctx)
	case KindInvite:
		ask = textos.EsperaInvitaSinQuien.T(ctx, title)
		if who != "" {
			ask = textos.EsperaInvitaPide.T(ctx, who, title)
		}
		if expires := it.More().Expires; !expires.IsZero() {
			return ask, textos.EsperaInvitaSi.T(ctx, day(expires))
		}
		return ask, textos.EsperaInvitaSiSin.T(ctx)
	case KindPurge:
		n, _ := strconv.Atoi(it.Title)
		return textos.EsperaBorradoPide.T(ctx, n), textos.EsperaBorradoSi.T(ctx)
	case porrevisar.KindQuestion:
		ask = textos.EsperaPregunta.T(ctx, who, title)
		q := it.More()
		fallback := short(q.Fallback)
		switch {
		case q.Blocked && fallback != "":
			return ask, textos.EsperaSiAparcada.T(ctx, who, day(q.Expires), fallback)
		case q.Blocked:
			return ask, textos.EsperaSiAparcadaNada.T(ctx, who, day(q.Expires))
		case fallback != "":
			return ask, textos.EsperaSiSigue.T(ctx, who, day(q.Expires), fallback)
		}
		return ask, textos.EsperaSiSigueNada.T(ctx, who, day(q.Expires))
	case porrevisar.KindApproval:
		what := textos.EsperaElCambio.T(ctx, it.Approval)
		if it.Trunk != "" {
			what = textos.EsperaElCambioTronco.T(ctx, it.Approval, it.Trunk)
		}
		return textos.EsperaAprobar.T(ctx, what, who, title), textos.EsperaSiAprobar.T(ctx)
	case porrevisar.KindDeploy:
		return textos.EsperaDespliegue.T(ctx, title), textos.EsperaSiDespliegue.T(ctx)
	case porrevisar.KindAsked:
		return textos.EsperaPedida.T(ctx, it.AskedBy, it.Number, title), textos.EsperaSiPedida.T(ctx)
	case porrevisar.KindVeto:
		return textos.EsperaVeto.T(ctx, it.Number, title), textos.EsperaSiVeto.T(ctx)
	case porrevisar.KindSince:
		return textos.EsperaCambiada.T(ctx, it.Number, title), textos.EsperaSiCambiada.T(ctx)
	case porrevisar.KindFree:
		return textos.EsperaLibre.T(ctx, it.Number, who, title), textos.EsperaSiLibre.T(ctx)
	case porrevisar.KindChange:
		ask = textos.EsperaRevisarCambio.T(ctx, it.AskedBy, it.Tx)
		if note := short(it.Note); note != "" {
			ask += ": " + note
		}
		return ask, textos.EsperaSiCambio.T(ctx)
	case porrevisar.KindProceeded:
		return textos.EsperaSiguio.T(ctx, who, title), textos.EsperaSiSiguio.T(ctx)
	case porrevisar.KindHeld:
		if _, revert := heldTx(it); revert {
			return textos.EsperaReversion.T(ctx, title), textos.EsperaSiReversion.T(ctx)
		}
		return textos.EsperaPrimero.T(ctx, who, title), textos.EsperaSiPrimero.T(ctx)
	case porrevisar.KindScript:
		return textos.EsperaGuion.T(ctx, it.ID, title), textos.EsperaSiGuion.T(ctx)
	case porrevisar.KindBrake:
		ask = textos.EsperaFreno.T(ctx, title)
		switch brake, _, _ := strings.Cut(it.ID, " "); brake {
		case "parada":
			return ask, textos.EsperaSiParada.T(ctx)
		case "cortacircuitos":
			return ask, textos.EsperaSiCortado.T(ctx)
		case "reparto":
			return ask, textos.EsperaSiReparto.T(ctx)
		case "pausa", "parado", "tope":
			return ask, textos.EsperaSiAgente.T(ctx, who)
		}
		return ask, textos.EsperaSiPresupuesto.T(ctx)
	case porrevisar.KindTries:
		return textos.EsperaIntentos.T(ctx, it.Number, title), textos.EsperaSiIntentos.T(ctx)
	case porrevisar.KindNoAgent:
		return textos.EsperaSinAgente.T(ctx, it.Number, title), textos.EsperaSiSinAgente.T(ctx)
	case porrevisar.KindCapped:
		return textos.EsperaPasado.T(ctx, it.Number, title), textos.EsperaSiPasado.T(ctx)
	case porrevisar.KindSaysStuck:
		return title, textos.EsperaSiAtascado.T(ctx) // el título ya dice quién y que está atascado
	case porrevisar.KindHelpOffer:
		return textos.EsperaOfrece.T(ctx, who, title), textos.EsperaSiOfrece.T(ctx)
	case porrevisar.KindSuggestion:
		return textos.EsperaSugerencia.T(ctx, who, title), textos.EsperaSiSugerencia.T(ctx)
	case porrevisar.KindReport:
		return textos.EsperaReporte.T(ctx, title), textos.EsperaSiReporte.T(ctx)
	case porrevisar.KindAppeal:
		return textos.EsperaApelacion.T(ctx, who, title), textos.EsperaSiApelacion.T(ctx)
	case porrevisar.KindIncident:
		if it.More().Mine {
			return textos.EsperaIncidenteTuyo.T(ctx, it.Number, title), textos.EsperaSiIncidenteTuyo.T(ctx)
		}
		return textos.EsperaIncidente.T(ctx, it.Number, title), textos.EsperaSiIncidente.T(ctx)
	}
	return title, ""
}
