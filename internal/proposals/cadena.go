package proposals

// Propuestas encadenadas: una abierta sobre otra que todavía no entró. En jig no hay ramas, así que la cadena es de jighub: la de
// arriba guarda sus cambios contra «el tronco más lo de las de debajo» (la capa `underlay`), y por eso enseña y cuenta solo lo
// suyo. Entra siempre de abajo arriba (inOrder, dentro de mergeable: el mismo sitio para «Unir», «Unir cuando pase», la web, la API
// y MCP). Mientras tenga algo sin entrar debajo no tiene tronco corto: probarla sobre principal no diría nada. Una de debajo que
// entró y hoy está revertida tampoco cuenta como dentro (revertedBelow).

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// MaxChain es cuántas propuestas caben en una cadena, contando la de abajo del todo.
const MaxChain = 5

// ---------- la capa: lo de las de debajo sobre el tronco ----------

type underlayKey struct{}

// underlay son los archivos que las de debajo dejan puestos sobre el @tx del tronco; nil: borrado. readBase la mira.
type underlay struct {
	project string
	tx      uint64
	files   map[string]*underFile
}

type underFile struct {
	content []byte
	exec    bool
}

func underlayOf(ctx context.Context, project string, tx uint64) *underlay {
	l, _ := ctx.Value(underlayKey{}).(*underlay)
	if l == nil || l.project != project || l.tx != tx {
		return nil
	}
	return l
}

// under son las que pr tiene debajo y todavía no entraron, de abajo arriba, cada una en la versión sobre la que está hecha la de
// encima. Los números bajan en cada paso (proposals_cadena), así que termina.
func (s *Service) under(ctx context.Context, p store.Project, pr Proposal) ([]Proposal, error) {
	return s.underAt(ctx, p, pr, 0)
}

// underAt es under visto desde un @N del tronco: las que entraron después de él tampoco estaban (0: ninguna de las que entraron).
func (s *Service) underAt(ctx context.Context, p store.Project, pr Proposal, since uint64) ([]Proposal, error) {
	var out []Proposal
	for n, rev := pr.Below, pr.BelowRev; n != 0; {
		low, err := s.Get(ctx, p, n)
		if errors.Is(err, ErrNotFound) {
			return nil, diTexto1(textos.RevisionAgentesCadenaNoExiste, n)
		}
		if err != nil {
			return nil, err
		}
		if low.State == StateMerged && (since == 0 || low.MergedTx <= since) {
			break // lo suyo ya está en el tronco, y lo de sus debajo también
		}
		low.Rev = rev
		out = append(out, low)
		n, rev = low.Below, low.BelowRev
	}
	slices.Reverse(out)
	return out, nil
}

// overlay devuelve un contexto en el que leer el @tx del tronco da además lo de under, puesto con la misma mezcla que «Unir».
func (s *Service) overlay(ctx context.Context, p store.Project, under []Proposal, tx uint64) (context.Context, error) {
	if len(under) == 0 {
		return ctx, nil
	}
	lay := &underlay{project: p.JigdProject, tx: tx, files: map[string]*underFile{}}
	ctx = context.WithValue(ctx, underlayKey{}, lay)
	for _, low := range under {
		m, _, err := s.planAt(ctx, p, low, tx) // con la capa ya puesta lee lo de las de más abajo y no la rehace
		if err != nil {
			return ctx, err
		}
		if len(m.clashes()) > 0 {
			return ctx, diTexto2(textos.RevisionAgentesCadenaYaNoEntra, low.Number, tx)
		}
		for _, it := range m.items {
			switch it.action {
			case actWrite:
				lay.files[it.change.Path] = &underFile{it.content, it.exec}
				if it.change.Op == "rename" && it.change.OldPath != "" {
					lay.files[it.change.OldPath] = nil
				}
			case actDelete:
				lay.files[it.change.Path] = nil
			}
		}
	}
	return ctx, nil
}

// stacked es overlay con lo que pr tiene debajo; sin nada, el mismo contexto.
func (s *Service) stacked(ctx context.Context, p store.Project, pr Proposal, tx uint64) (context.Context, error) {
	if pr.Below == 0 || underlayOf(ctx, p.JigdProject, tx) != nil {
		return ctx, nil
	}
	under, err := s.under(ctx, p, pr)
	if err != nil {
		return ctx, err
	}
	return s.overlay(ctx, p, under, tx)
}

// overBase es stacked para leer la base de la versión actual tal como era en tx: cuenta también lo de las de debajo que
// entraron después de ese @N.
func (s *Service) overBase(ctx context.Context, p store.Project, pr Proposal, tx uint64) (context.Context, error) {
	if pr.Below == 0 || underlayOf(ctx, p.JigdProject, tx) != nil {
		return ctx, nil
	}
	under, err := s.underAt(ctx, p, pr, tx)
	if err != nil {
		return ctx, err
	}
	return s.overlay(ctx, p, under, tx)
}

// ---------- abrir ----------

// onto comprueba que u puede abrir una propuesta sobre la #in.On y devuelve la cadena que queda debajo, de abajo arriba. Solo del
// mismo proyecto (los números son suyos) y del mismo tronco. Una que no se puede leer se contesta como una que no existe.
func (s *Service) onto(ctx context.Context, p store.Project, u store.User, in Input) ([]Proposal, error) {
	if in.Source != nil {
		return nil, diTexto(textos.RevisionAgentesCadenaDeOtroProyecto)
	}
	unreadable := diTexto1(textos.RevisionAgentesCadenaNoHay, in.On)
	if s.access != nil && !s.access.Can(ctx, authz.ActorIn(ctx, u), authz.ProjectRead, authz.ProjectRes(p)) {
		return nil, unreadable
	}
	low, err := s.Get(ctx, p, in.On)
	if errors.Is(err, ErrNotFound) {
		return nil, unreadable
	}
	if err != nil {
		return nil, err
	}
	switch {
	case low.State == StateMerged:
		return nil, diTexto1(textos.RevisionAgentesCadenaYaEntro, low.Number)
	case low.State != StateOpen:
		return nil, diTexto1(textos.RevisionAgentesCadenaCerrada, low.Number)
	case low.Trunk != trunks.Principal:
		return nil, diTexto1(textos.RevisionAgentesCadenaOtroTronco, low.Number)
	}
	under, err := s.under(ctx, p, low)
	if err != nil {
		return nil, err
	}
	if len(under)+2 > MaxChain {
		return nil, diTexto1(textos.RevisionAgentesCadenaLlenaYa, MaxChain)
	}
	return append(under, low), nil
}

// ---------- el orden ----------

// inOrder: nada entra antes que lo que tiene debajo. Lo llama mergeable.
func (s *Service) inOrder(ctx context.Context, pr Proposal) error {
	if pr.Below == 0 {
		return nil
	}
	low, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: pr.project, Number: int32(pr.Below)})
	if err != nil {
		return err // ante la duda, no se une
	}
	switch low.State {
	case StateMerged:
		n, err := s.revertedBelow(ctx, pr, s.jigReverts())
		if err != nil {
			return err // ante la duda, no se une
		}
		if n != 0 {
			return decir(func(c context.Context) string {
				return textos.RevisionAgentesCadenaDebajoRevertida.T(c, pr.Number, n) + textos.RevisionAgentesCadenaDebajoRevertidaQue.T(c, n, pr.Number)
			})
		}
		return nil
	case StateClosed:
		return decir(func(c context.Context) string {
			return textos.RevisionAgentesCadenaDebajoCerrada.T(c, pr.Number, pr.Below) + textos.RevisionAgentesCadenaDebajoCerradaQue.T(c, pr.Below, pr.Number)
		})
	}
	return diTexto3(textos.RevisionAgentesCadenaPrimero, pr.Number, pr.Below, pr.Below)
}

// revertedBelow es la primera de las que pr tiene debajo, bajando, que entró y hoy está revertida (0: ninguna). Es la misma
// cuenta que la de las dependencias (markReverted).
func (s *Service) revertedBelow(ctx context.Context, pr Proposal, lq revertLog) (int, error) {
	var merged []Dependency
	for n, seen := pr.Below, 0; n != 0 && seen < 4*MaxChain; seen++ {
		low, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: pr.project, Number: int32(n)})
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			return 0, err
		}
		if low.State == StateMerged && low.MergedTx != nil {
			merged = append(merged, Dependency{Number: n, State: StateMerged, project: low.ProjectID,
				trunk: cmp.Or(low.Trunk, trunks.Principal), mergedTx: uint64(*low.MergedTx)})
		}
		n = 0
		if low.BelowNumber != nil {
			n = int(*low.BelowNumber)
		}
	}
	if err := s.markReverted(ctx, merged, lq); err != nil {
		return 0, err
	}
	for _, d := range merged {
		if d.State == StateReverted {
			return d.Number, nil
		}
	}
	return 0, nil
}

// ---------- ver la cadena ----------

// Link es un eslabón de la cadena.
type Link struct {
	Number, Version int
	Title, State    string // State como Proposal.Visible
}

// Chain es la cadena vista desde una propuesta.
type Chain struct {
	// Below son las que tiene debajo, de abajo arriba (también las que ya entraron); Above, las abiertas que van encima.
	Below, Above []Link
	// Waiting: hay algo debajo que no ha entrado, así que esta no puede entrar.
	Waiting bool
	// Status es qué le pasa con la de abajo, para enseñar ("" si nada).
	Status string
	// Stale: la de abajo tiene una versión que esta todavía no vio. Orphan: algo de debajo se cerró sin entrar o entró y se
	// revirtió (se puede quitar de la cadena).
	Stale, Orphan bool
	// Reverted es la de debajo que entró y hoy está revertida (0: ninguna).
	Reverted int
	// Updating: se quedó atrás y se está poniendo al día sola. Failed: por qué no se pudo.
	Updating bool
	Failed   string
	say      func(context.Context) string // Status en otro idioma
}

// StatusIn es Status en el idioma de ctx. Status va en español, que es lo que lee la API.
func (c Chain) StatusIn(ctx context.Context) string {
	if c.say == nil || idioma.Actual(ctx) == idioma.ES {
		return c.Status
	}
	return c.say(ctx)
}

func linkOf(pr Proposal) Link {
	return Link{Number: pr.Number, Version: pr.Rev, Title: pr.Title, State: pr.Visible()}
}

// Chain lee la cadena de pr. No autoriza nada: quien puede leer pr puede leer las demás, que son del mismo proyecto.
func (s *Service) Chain(ctx context.Context, p store.Project, pr Proposal) (Chain, error) {
	var c Chain
	var lows []Proposal // de la de justo debajo hacia abajo
	for n := pr.Below; n != 0 && len(c.Below) < 4*MaxChain; {
		x, err := s.Get(ctx, p, n)
		if errors.Is(err, ErrNotFound) {
			break
		}
		if err != nil {
			return c, err
		}
		lows = append(lows, x)
		c.Below = append(c.Below, linkOf(x))
		n = x.Below
	}
	slices.Reverse(c.Below)
	seen := map[uuid.UUID]bool{}
	for next := []int{pr.Number}; len(next) > 0 && len(c.Above) < 4*MaxChain; next = next[1:] {
		rows, err := s.q.ListProposalsAbove(ctx, store.ListProposalsAboveParams{ProjectID: p.ID, BelowNumber: int32(next[0])})
		if err != nil {
			return c, err
		}
		for _, r := range rows {
			if !seen[r.ID] {
				seen[r.ID] = true
				c.Above = append(c.Above, linkOf(fromRow(r)))
				next = append(next, int(r.Number))
			}
		}
	}
	if pr.State != StateOpen || len(lows) == 0 {
		return c, nil
	}
	low := lows[0]
	if low.State == StateMerged {
		var err error
		if c.Reverted, err = s.revertedBelow(ctx, pr, s.jigReverts()); err != nil {
			// Para enseñarlo vale lo que sabe el índice; «Unir» no se fía de esto (inOrder).
			slog.WarnContext(ctx, "propuestas: no se pudo leer de jig lo revertido", "propuesta", pr.Number, "error", err)
			if c.Reverted, err = s.revertedBelow(ctx, pr, noRevertLog{}); err != nil {
				return c, err
			}
		}
	}
	c.Waiting = low.State != StateMerged || c.Reverted != 0
	c.say = belowStatus(pr, low)
	if reverted := c.Reverted; reverted != 0 {
		c.say = func(ctx context.Context) string { return textos.RevisionAgentesCadenaEstadoRevertida.T(ctx, reverted) }
	}
	es := idioma.Con(ctx, "es")
	if c.say != nil {
		c.Status = c.say(es)
	}
	c.Stale = low.State == StateOpen && low.Rev != pr.BelowRev
	c.Orphan = low.State == StateClosed || c.Reverted != 0
	if behind(pr, low) {
		c.Failed = restackFailed(pr, low)
		c.Updating = c.Failed == ""
	}
	if c.Waiting {
		why, err := s.stuckBelow(es, p, lows)
		if err != nil {
			return c, err
		}
		if why != "" {
			c.Status += " " + why
			if idioma.Actual(ctx) != idioma.ES {
				if why, err = s.stuckBelow(ctx, p, lows); err != nil {
					return c, err
				}
				head := c.say
				c.say = func(ctx context.Context) string {
					if head == nil {
						return why
					}
					return head(ctx) + " " + why
				}
			}
		}
	}
	return c, nil
}

// belowStatus dice qué le pasa a la abierta pr con la de justo debajo; nil si nada.
func belowStatus(pr, low Proposal) func(context.Context) string {
	var head func(context.Context) string
	switch {
	case low.State == StateClosed:
		return func(ctx context.Context) string { return textos.RevisionAgentesCadenaEstadoCerrada.T(ctx, low.Number) }
	case low.State == StateMerged && !behind(pr, low):
		return nil
	case low.State == StateMerged:
		head = func(ctx context.Context) string {
			return textos.RevisionAgentesCadenaEstadoEntro.T(ctx, low.Number, low.MergedTx)
		}
	case behind(pr, low):
		head = func(ctx context.Context) string {
			return textos.RevisionAgentesCadenaEstadoCambio.T(ctx, low.Number, low.Rev)
		}
	default:
		return func(ctx context.Context) string { return textos.RevisionAgentesCadenaEstadoEncima.T(ctx, low.Number) }
	}
	why := restackFailed(pr, low)
	return func(ctx context.Context) string {
		if why != "" {
			return textos.RevisionAgentesCadenaNoSePusoAlDia.T(ctx, head(ctx), why)
		}
		return textos.RevisionAgentesCadenaPoniendose.T(ctx, head(ctx))
	}
}

// sameResult dice si changes dejan los mismos archivos con el mismo contenido que la versión rev de pr: entonces las de encima
// siguen hechas sobre lo mismo.
func (s *Service) sameResult(ctx context.Context, pr Proposal, rev int, changes []Change) bool {
	old, err := s.Files(ctx, pr, rev)
	if err != nil || len(old) != len(changes) {
		return false
	}
	was := map[string]string{}
	for _, c := range old {
		was[c.Path] = c.Op + " " + c.OldPath + " " + c.NewHash
	}
	for _, c := range changes {
		if v, ok := was[c.Path]; !ok || v != c.Op+" "+c.OldPath+" "+c.NewHash {
			return false
		}
	}
	return true
}

// ---------- avisar y quitar de la cadena (ponerse al día sola: puesta_al_dia.go) ----------

// authorNow es la cuenta de quien propuso, si hoy sigue pudiendo proponer aquí.
func (s *Service) authorNow(ctx context.Context, p store.Project, row store.Proposal) (store.User, error) {
	if row.AuthorID == nil {
		return store.User{}, diTexto(textos.RevisionAgentesCadenaSinCuenta)
	}
	u, err := s.q.GetUser(ctx, *row.AuthorID)
	if err != nil {
		return u, err
	}
	now, err := s.q.GetProjectByID(ctx, p.ID)
	if err != nil {
		return u, err
	}
	switch {
	case u.DisabledAt.Valid:
		return u, diTexto(textos.RevisionAgentesCadenaCuentaDesactivada)
	case now.ArchivedAt.Valid:
		return u, diTexto(textos.RevisionAgentesCadenaArchivado)
	case s.access != nil && !s.access.Can(ctx, authz.ActorOf(u), authz.ProjectPropose, authz.ProjectRes(now)):
		return u, diTexto1(textos.RevisionAgentesCadenaYaNoPropone, u.Handle)
	}
	if err := s.mayStillPropose(ctx, now, u); err != nil {
		return u, err
	}
	return u, nil
}

// tellAbove avisa a quienes tienen algo justo encima de la #number de que la de abajo se cerró o cambió. Al mirarlas se ve.
func (s *Service) tellAbove(ctx context.Context, p store.Project, number int, by *uuid.UUID, who string, what idioma.Texto) {
	rows, err := s.q.ListProposalsAbove(ctx, store.ListProposalsAboveParams{ProjectID: p.ID, BelowNumber: int32(number)})
	if err != nil {
		slog.Warn("propuestas: no se pudo avisar a lo que va encima", "proyecto", p.Slug, "propuesta", number, "error", err)
		return
	}
	for _, r := range rows {
		if to, ok := recipientOf(r); ok && (by == nil || to != *by) {
			s.notifyAuthorIn(ctx, p, r, by, who, what.T, "cadena")
		}
	}
}

// Unstack quita de la cadena una abierta cuya de abajo se cerró sin entrar (o entró y se revirtió): sus cambios pasan a ir sobre
// el tronco, en una versión nueva, si entran limpios. Con la de abajo abierta no se puede: sería colarse.
func (s *Service) Unstack(ctx context.Context, p store.Project, u store.User, number, version int) (Proposal, error) {
	// La cadena la puso quien propuso: como con las dependencias, lo que puso una persona no lo quita un agente.
	if agentID(ctx, u) != uuid.Nil {
		pr, err := s.Get(ctx, p, number)
		if err != nil {
			return Proposal{}, err
		}
		if pr.Author.Kind != "agent" {
			return Proposal{}, forbidSaid(func(c context.Context) string { return textos.RevisionAgentesCadenaQuitaPersona.T(c, number) })
		}
	}
	return s.rebase(ctx, p, u, number, version, rebaseOpts{unstack: true})
}
