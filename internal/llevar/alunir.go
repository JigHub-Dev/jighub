package llevar

// «Llevar al unirse» (docs/diseno/LLEVAR-AL-UNIR.md): en una propuesta se piden los troncos de versión a los que debe llegar y,
// cuando entra en principal, un trabajo hace el `graft` de cada uno a nombre de quien lo pidió, con el permiso que tenga entonces.
// Es el mismo camino que llevarlo a mano (Apply): no se salta ninguna regla del tronco de destino.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// Cómo está una petición.
const (
	BackportWaiting = "waiting" // la propuesta no ha entrado, o el trabajo aún no corrió
	BackportDone    = "done"
	BackportHeld    = "held" // una zona protegida del destino la retuvo: entra cuando se apruebe
	BackportFailed  = "failed"
)

// MaxBackportTrunks es cuántos troncos se piden de una vez.
const MaxBackportTrunks = 10

// maxBackportTries es cuántas veces se prueba con la puerta del destino cerrada: con la espera que se dobla, cerca de una semana.
const maxBackportTries = 20

// Backports es llevar al unirse. Gate (en Service) solo hace falta para Run.
type Backports struct {
	Service
	Props *proposals.Service
}

// Backport es un tronco pedido.
type Backport struct {
	Trunk, State string
	As           uint64 // el @K del destino
	Reason, By   string // son de los miembros del proyecto
	Since        time.Time
}

// InTrunk es un tronco que hoy tiene el cambio de una propuesta unida.
type InTrunk struct {
	Trunk        string
	As, BornFrom uint64
}

// BackportView es lo que una propuesta dice de sus troncos.
type BackportView struct {
	Number    int
	MergedTx  uint64 // 0: todavía no entró
	In        []InTrunk
	Requests  []Backport
	Available []string // troncos abiertos que se pueden pedir
}

// View dice en qué troncos está ya pr, qué se pidió y qué más se puede pedir.
func (s Backports) View(ctx context.Context, p store.Project, pr proposals.Proposal) (BackportView, error) {
	out := BackportView{Number: pr.Number}
	rows, err := s.Q.ListProposalBackports(ctx, pr.ID)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		b := Backport{Trunk: r.Trunk, State: r.State, Reason: r.Reason, By: r.RequestedHandle, Since: r.CreatedAt.Time}
		if r.AsTx != nil {
			b.As = uint64(*r.AsTx)
		}
		out.Requests = append(out.Requests, b)
	}
	if pr.Trunk != trunks.Principal || pr.State == proposals.StateClosed && len(rows) == 0 {
		return out, nil
	}
	ctx = jigd.WithTrunk(ctx, "")
	list, err := s.JD.Trunks(ctx, p.JigdProject)
	if err != nil {
		return out, err
	}
	where := map[string]trunks.Presence{}
	if pr.State == proposals.StateMerged && pr.MergedTx > 1 {
		out.MergedTx = pr.MergedTx
		sh, err := s.JD.Show(ctx, p.JigdProject, pr.MergedTx)
		if err != nil {
			return out, err
		}
		// La misma función que «dónde está» y «qué le falta» (trunks.Chain).
		graph := trunks.FromInfos(list.Trunks)
		into, away := trunks.GraftsOfShow(trunks.Principal, pr.MergedTx, sh)
		trunks.AddGrafts(graph, append(into, away...))
		if where, err = trunks.NewChain(graph, trunks.ProjectReverts(s.JD, s.Q, p)).Where(ctx, pr.MergedTx); err != nil {
			return out, err
		}
	}
	for name, w := range where {
		if trunks.ProposalOf(name) == 0 {
			out.In = append(out.In, InTrunk{Trunk: name, As: w.As, BornFrom: w.BornFrom})
		}
	}
	slices.SortFunc(out.In, func(a, b InTrunk) int { return strings.Compare(a.Trunk, b.Trunk) })
	// Lo que ya se aprobó está en el tronco; lo rechazado se dice (y se puede volver a pedir) sin esperar al barrido.
	for i, b := range out.Requests {
		if w, ok := where[b.Trunk]; ok && (b.State == BackportHeld || b.State == BackportFailed) {
			out.Requests[i].State, out.Requests[i].As, out.Requests[i].Reason = BackportDone, w.As, ""
			continue
		}
		if b.State != BackportHeld {
			continue
		}
		open := slices.ContainsFunc(list.Trunks, func(t jigd.TrunkInfo) bool { return t.Name == b.Trunk && openVersionTrunk(t) })
		state, as, reason, err := s.heldFate(ctx, p, rows[i], open)
		if err == nil && state != "" {
			out.Requests[i].State, out.Requests[i].As, out.Requests[i].Reason = state, as, reason
		}
	}
	if pr.State == proposals.StateClosed {
		return out, nil
	}
	for _, t := range list.Trunks {
		_, has := where[t.Name]
		asked := slices.ContainsFunc(out.Requests, func(b Backport) bool {
			return b.Trunk == t.Name && (b.State == BackportWaiting || b.State == BackportHeld)
		})
		if !has && !asked && openVersionTrunk(t) {
			out.Available = append(out.Available, t.Name)
		}
	}
	return out, nil
}

// openVersionTrunk dice si a t se puede llevar un cambio: abierto y ni principal ni la copia de una propuesta.
func openVersionTrunk(t jigd.TrunkInfo) bool {
	return t.Name != trunks.Principal && trunks.ProposalOf(t.Name) == 0 && !t.IsClosed()
}

// trunkNames limpia la lista pedida: sin vacíos ni repetidos.
func trunkNames(in []string) []string {
	var out []string
	for _, n := range in {
		if n = strings.TrimSpace(n); n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func (s Backports) proposal(ctx context.Context, p store.Project, number int) (proposals.Proposal, error) {
	pr, err := s.Props.Get(ctx, p, number)
	if errors.Is(err, proposals.ErrNotFound) {
		return pr, fallo(http.StatusNotFound, "not_found", textos.ProyectoBaseBLlevarSinPropuesta.T)
	}
	return pr, err
}

// asking comprueba que actor pueda hoy entrar cambios: pedirlo exige lo mismo que llevarlo a mano.
func (s Backports) asking(ctx context.Context, p store.Project, actor authz.Actor, session *uuid.UUID) (proposals.Cred, store.User, error) {
	cred, err := s.Props.CredOf(ctx, actor, session)
	if err != nil {
		return cred, store.User{}, err
	}
	_, u, lost, err := s.Props.Requester(ctx, p, actor.ID, cred)
	if err != nil {
		return cred, u, err
	}
	if lost != "" {
		return cred, u, fallo(http.StatusForbidden, "forbidden", func(ctx context.Context) string { return textos.ProyectoBaseBLlevarNoSePuede.T(ctx, lost) })
	}
	if p.ArchivedAt.Valid {
		return cred, u, fallo(http.StatusForbidden, "forbidden", textos.ProyectoBaseBLlevarArchivado.T)
	}
	return cred, u, nil
}

// Request deja pedido que la #number llegue a names. Si ya entró, se lleva enseguida. Pedir otra vez un tronco lo vuelve a intentar.
func (s Backports) Request(ctx context.Context, p store.Project, number int, actor authz.Actor, session *uuid.UUID, names []string) error {
	pr, err := s.proposal(ctx, p, number)
	if err != nil {
		return err
	}
	switch {
	case pr.State == proposals.StateClosed:
		return fallo(http.StatusConflict, "conflict", func(ctx context.Context) string { return textos.ProyectoBaseBLlevarSinUnir.T(ctx, number) })
	case pr.Trunk != trunks.Principal:
		return fallo(http.StatusUnprocessableEntity, "invalid", textos.ProyectoBaseBLlevarSoloPrincipal.T)
	}
	names = trunkNames(names)
	if len(names) == 0 {
		return fallo(http.StatusUnprocessableEntity, "invalid", textos.ProyectoBaseBLlevarDiTroncos.T)
	}
	if len(names) > MaxBackportTrunks {
		return fallo(http.StatusUnprocessableEntity, "invalid", func(ctx context.Context) string {
			return textos.ProyectoBaseBLlevarMaxTroncos.T(ctx, MaxBackportTrunks)
		})
	}
	cred, u, err := s.asking(ctx, p, actor, session)
	if err != nil {
		return err
	}
	list, err := s.JD.Trunks(jigd.WithTrunk(ctx, ""), p.JigdProject)
	if err != nil {
		return err
	}
	for _, name := range names { // o todos o ninguno
		if !slices.ContainsFunc(list.Trunks, func(t jigd.TrunkInfo) bool { return t.Name == name && openVersionTrunk(t) }) {
			return NoTarget(name)
		}
	}
	for _, name := range names {
		if err := s.Q.UpsertProposalBackport(ctx, store.UpsertProposalBackportParams{ProposalID: pr.ID, ProjectID: p.ID, Trunk: name,
			RequestedBy: u.ID, TokenID: cred.Token, SessionID: cred.Session, GrantID: cred.Grant, AppScope: cred.Scope}); err != nil {
			return err
		}
	}
	s.Props.Note(ctx, p, number, &u, "proposal_backport_on", map[string]any{"trunk": strings.Join(names, ", ")})
	if pr.State == proposals.StateMerged {
		s.Props.KickBackports(context.WithoutCancel(ctx), p, pr.ID, number)
	}
	return nil
}

// Cancel quita lo pedido para un tronco mientras no haya entrado.
func (s Backports) Cancel(ctx context.Context, p store.Project, number int, actor authz.Actor, session *uuid.UUID, trunk string) error {
	pr, err := s.proposal(ctx, p, number)
	if err != nil {
		return err
	}
	_, u, err := s.asking(ctx, p, actor, session)
	if err != nil {
		return err
	}
	trunk = strings.TrimSpace(trunk)
	// Lo que estaba retenido y ya se rechazó se apunta antes: así se puede quitar.
	rows, err := s.Q.ListProposalBackports(ctx, pr.ID)
	if err != nil {
		return err
	}
	if err := s.settleHeld(ctx, p, pr, rows); err != nil {
		return err
	}
	n, err := s.Q.DeleteProposalBackport(ctx, store.DeleteProposalBackportParams{ProposalID: pr.ID, Trunk: trunk})
	if err != nil {
		return err
	}
	if n == 0 {
		return fallo(http.StatusNotFound, "not_found", func(ctx context.Context) string { return textos.ProyectoBaseBLlevarNadaPedido.T(ctx, trunk) })
	}
	s.Props.Note(ctx, p, number, &u, "proposal_backport_off", map[string]any{"trunk": trunk})
	return nil
}

// Run lleva lo que espera de la #number, si ya entró. El error es pasajero; last: es el último intento. Devuelve el @N con el que
// entró (0: no había nada que mirar).
func (s Backports) Run(ctx context.Context, p store.Project, number int, last bool) (uint64, error) {
	pr, err := s.Props.Get(ctx, p, number)
	if errors.Is(err, proposals.ErrNotFound) {
		return 0, nil
	}
	if err != nil || pr.State != proposals.StateMerged || pr.Trunk != trunks.Principal || pr.MergedTx == 0 {
		return 0, err
	}
	rows, err := s.Q.ListProposalBackports(ctx, pr.ID)
	if err != nil {
		return pr.MergedTx, err
	}
	var retry []error
	if err := s.settleHeld(ctx, p, pr, rows); err != nil {
		retry = append(retry, err)
	}
	for _, r := range rows {
		// Lo frenado con la puerta cerrada espera su hora, aunque este trabajo lo haya encolado otra petición.
		if r.State != BackportWaiting || r.RetryAt.Valid && r.RetryAt.Time.After(time.Now()) {
			continue
		}
		if err := s.carry(ctx, p, pr, r, last); err != nil {
			retry = append(retry, fmt.Errorf("%s: %w", r.Trunk, err))
		}
	}
	return pr.MergedTx, errors.Join(retry...)
}

// carry lleva una. Devuelve error solo si conviene volver a intentarlo.
func (s Backports) carry(ctx context.Context, p store.Project, pr proposals.Proposal, r store.ListProposalBackportsRow, last bool) error {
	// Con la cuenta, el token o la sesión como están ahora: quien ya no puede no lleva nada.
	act, u, lost, err := s.Props.Requester(ctx, p, r.RequestedBy,
		proposals.Cred{Token: r.TokenID, Session: r.SessionID, Grant: r.GrantID, Scope: r.AppScope})
	switch {
	case err != nil: // no saberlo no es que no pueda: sigue esperando y el barrido lo vuelve a pedir
		return err
	case lost != "":
		return s.failed(ctx, p, pr, r, lost)
	case p.ArchivedAt.Valid:
		return s.failed(ctx, p, pr, r, textos.ProyectoBaseBLlevarProyectoArchivado.En(idioma.ES))
	}
	actor, ok := authz.ActorFrom(act)
	if !ok {
		actor = authz.ActorOf(u)
	}
	done, err := s.Apply(act, actor, p, pr.MergedTx, r.Trunk, u, fmt.Sprintf("Al unirse la propuesta #%d", pr.Number), // idioma: no: va a la historia de jig
		fmt.Sprintf("al-unir:%s:%d", pr.ID, r.CreatedAt.Time.UnixNano()))
	if err != nil {
		var clash *ClashError
		if errors.As(err, &clash) {
			return s.failed(ctx, p, pr, r, clashReason(clash))
		}
		e := Explain(err)
		switch {
		case e != nil && e.Code == "cannot_land_now": // congelado o frenado: se vuelve a probar
			return s.delay(ctx, p, pr, r, e.Msg)
		case e == nil && !last, e != nil && e.Status == http.StatusServiceUnavailable && !last:
			return err
		case e == nil:
			return s.delay(ctx, p, pr, r, textos.ProyectoBaseBLlevarSinContestar.En(idioma.ES))
		case e.Status == http.StatusServiceUnavailable:
			return s.delay(ctx, p, pr, r, e.Msg)
		case e.Code == "nothing_to_graft":
			_, err := s.record(ctx, pr, r, BackportDone, 0, e.Msg, "")
			return err
		case e.Code == "not_found":
			return s.failed(ctx, p, pr, r, textos.ProyectoBaseBLlevarTroncoCerrado.En(idioma.ES))
		}
		return s.failed(ctx, p, pr, r, e.Msg)
	}
	detail := map[string]any{"source": pr.MergedTx, "trunk": r.Trunk, "proyecto": p.Slug, "origen": "al_unir", "propuesta": pr.Number}
	if done.Pending {
		detail["pending"], detail["approval"] = true, done.Approval
		ok, err := s.record(ctx, pr, r, BackportHeld, 0, "", done.Approval)
		if err != nil || !ok {
			return err
		}
		s.Props.Note(ctx, p, pr.Number, nil, "proposal_backport_held", map[string]any{"trunk": r.Trunk})
		s.Props.TellAsker(ctx, p, pr.Number, r.RequestedBy, func(c context.Context) string { return textos.UnionZonaLlevarEspera.T(c, pr.Number, r.Trunk) },
			fmt.Sprintf("llevar-%s-%d", r.Trunk, r.CreatedAt.Time.UnixNano()))
	} else {
		detail["as"] = done.Tx
		ok, err := s.record(ctx, pr, r, BackportDone, done.Tx, "", "")
		if err != nil || !ok {
			return err
		}
		s.Props.Note(ctx, p, pr.Number, nil, "proposal_backport_done", map[string]any{"trunk": r.Trunk, "as": done.Tx, "already": done.Already})
	}
	if !done.Already {
		audit.New(s.Q).Log(context.WithoutCancel(ctx), audit.Event{OrgID: &p.OrgID, Action: "code.graft", ResourceKind: "project",
			ResourceID: p.ID.String(), Detail: detail}.By(authz.ActorOf(u)))
	}
	return nil
}

// record apunta en qué quedó; false: otro lo apuntó antes o se volvió a pedir.
func (s Backports) record(ctx context.Context, pr proposals.Proposal, r store.ListProposalBackportsRow, state string, as uint64, reason, approval string) (bool, error) {
	var asTx *int64
	if as > 0 {
		v := int64(as)
		asTx = &v
	}
	n, err := s.Q.SetProposalBackport(context.WithoutCancel(ctx), store.SetProposalBackportParams{State: state, AsTx: asTx, Reason: reason,
		Approval: approval, ProposalID: pr.ID, Trunk: r.Trunk, CreatedAt: r.CreatedAt})
	return n == 1, err
}

// failed deja dicho que no se llevó, en la conversación y con un aviso.
func (s Backports) failed(ctx context.Context, p store.Project, pr proposals.Proposal, r store.ListProposalBackportsRow, reason string) error {
	ok, err := s.record(ctx, pr, r, BackportFailed, 0, reason, "")
	if err != nil || !ok {
		return err
	}
	s.sayFailed(ctx, p, pr, r, reason)
	return nil
}

// sayFailed lo cuenta en la conversación y avisa a quien lo pidió.
func (s Backports) sayFailed(ctx context.Context, p store.Project, pr proposals.Proposal, r store.ListProposalBackportsRow, reason string) {
	s.Props.Note(ctx, p, pr.Number, nil, "proposal_backport_failed", map[string]any{"trunk": r.Trunk, "reason": reason})
	s.Props.TellAsker(ctx, p, pr.Number, r.RequestedBy, func(c context.Context) string { return textos.UnionZonaLlevarNo.T(c, pr.Number, r.Trunk) },
		fmt.Sprintf("llevar-no-%s-%d", r.Trunk, r.CreatedAt.Time.UnixNano()))
}

// delay deja esperando lo que la puerta del destino frenó. Solo lo cuenta la primera vez y cuando cambia el motivo.
func (s Backports) delay(ctx context.Context, p store.Project, pr proposals.Proposal, r store.ListProposalBackportsRow, reason string) error {
	if r.Tries+1 >= maxBackportTries {
		return s.failed(ctx, p, pr, r, reason+textos.ProyectoBaseBLlevarDiasProbando.En(idioma.ES))
	}
	n, err := s.Q.DelayProposalBackport(context.WithoutCancel(ctx), store.DelayProposalBackportParams{Reason: reason,
		ProposalID: pr.ID, Trunk: r.Trunk, CreatedAt: r.CreatedAt})
	if err != nil || n != 1 || r.Reason == reason {
		return err
	}
	s.Props.Note(ctx, p, pr.Number, nil, "proposal_backport_waiting", map[string]any{"trunk": r.Trunk, "reason": reason})
	s.Props.TellAsker(ctx, p, pr.Number, r.RequestedBy, func(c context.Context) string { return textos.UnionZonaLlevarPendiente.T(c, pr.Number, r.Trunk) },
		fmt.Sprintf("llevar-espera-%s-%d", r.Trunk, r.CreatedAt.Time.UnixNano()))
	return nil
}

// heldFate mira en jig la aprobación que retiene r. state vacío: sigue esperando. open: el destino sigue abierto.
func (s Backports) heldFate(ctx context.Context, p store.Project, r store.ListProposalBackportsRow, open bool) (state string, as uint64, reason string, err error) {
	var a jigd.Approval
	if r.Approval != "" {
		a, err = s.JD.Approval(jigd.WithTrunk(ctx, r.Trunk), p.JigdProject, r.Approval)
		if err != nil && !jigd.IsNotFound(err) {
			return "", 0, "", err
		}
	}
	switch {
	case a.State == "landed" && a.Tx != nil:
		return BackportDone, *a.Tx, "", nil
	case a.State == "rejected" && approvals.Withdrawn(a):
		return BackportFailed, 0, textos.ProyectoBaseBLlevarRetirada.En(idioma.ES), nil
	case a.State == "rejected":
		reason = textos.ProyectoBaseBLlevarRechazada.En(idioma.ES)
		if a.Decision != nil && a.Decision.Reason != "" {
			reason += ": " + a.Decision.Reason
		}
		return BackportFailed, 0, reason, nil
	case a.State == "blocked":
		reason = textos.ProyectoBaseBLlevarBloqueada.En(idioma.ES)
		if m := a.ReportMessage(); m != "" {
			reason += ": " + m
		}
		return BackportFailed, 0, reason, nil
	case a.State != "approved" && a.State != "landed" && !open:
		return BackportFailed, 0, textos.ProyectoBaseBLlevarSinAprobar.En(idioma.ES), nil
	}
	return "", 0, "", nil
}

// settleHeld apunta lo que jig ya contestó de lo retenido, lo cuenta y avisa. rows queda como estaba.
func (s Backports) settleHeld(ctx context.Context, p store.Project, pr proposals.Proposal, rows []store.ListProposalBackportsRow) error {
	if !slices.ContainsFunc(rows, func(r store.ListProposalBackportsRow) bool { return r.State == BackportHeld }) {
		return nil
	}
	list, err := s.JD.Trunks(jigd.WithTrunk(ctx, ""), p.JigdProject)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range rows {
		if r.State != BackportHeld {
			continue
		}
		open := slices.ContainsFunc(list.Trunks, func(t jigd.TrunkInfo) bool { return t.Name == r.Trunk && openVersionTrunk(t) })
		state, as, reason, err := s.heldFate(ctx, p, r, open)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Trunk, err))
			continue
		}
		if state == "" {
			state = BackportHeld // se miró y sigue igual
		}
		var asTx *int64
		if as > 0 {
			v := int64(as)
			asTx = &v
		}
		n, err := s.Q.SettleHeldProposalBackport(context.WithoutCancel(ctx), store.SettleHeldProposalBackportParams{State: state,
			AsTx: asTx, Reason: reason, ProposalID: pr.ID, Trunk: r.Trunk, CreatedAt: r.CreatedAt})
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("%s: %w", r.Trunk, err))
		case n != 1:
		case state == BackportFailed:
			s.sayFailed(ctx, p, pr, r, reason)
		case state == BackportDone:
			s.Props.Note(ctx, p, pr.Number, nil, "proposal_backport_done", map[string]any{"trunk": r.Trunk, "as": as})
		}
	}
	return errors.Join(errs...)
}

// clashReason dice en qué archivos choca y cómo llevarlo a mano.
func clashReason(c *ClashError) string {
	const max = 5
	var paths []string
	for _, x := range c.Clashes {
		if len(paths) == max {
			paths = append(paths, textos.ProyectoBaseBLlevarYMas.T(textos.ProyectoBaseBEnEspanol, len(c.Clashes)-max))
			break
		}
		paths = append(paths, x.Path)
	}
	return textos.ProyectoBaseBLlevarChoqueArchivos.T(textos.ProyectoBaseBEnEspanol, strings.Join(paths, ", "), c.Tx)
}
