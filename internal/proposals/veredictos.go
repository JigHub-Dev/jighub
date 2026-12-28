package proposals

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/approvals"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
)

// Revisar una propuesta (docs/diseno/REVISAR-PROPUESTAS.md): quien revisa deja un veredicto sobre una versión. Al enviarlo solo se
// comprueba quién puede opinar; si cuenta para unir se mira al unir, con los permisos de ese momento.

// Los veredictos.
const (
	VerdictApprove = "approve"
	VerdictChanges = "request_changes"
	VerdictComment = "comment"
)

// MaxDismissReason es el largo del motivo al descartar un veredicto.
const MaxDismissReason = 200

// VerdictInput es lo que manda quien revisa.
type VerdictInput struct {
	Version int // la que revisó
	Verdict string
	Body    string      // el resumen; obligatorio salvo en el visto bueno
	Actor   authz.Actor // con Token si la petición vino con uno
	// Comments son comentarios por línea que se publican con el veredicto, como una sola revisión (API, MCP, `jh`).
	Comments []conv.CommentInput
}

// Verdict es un veredicto vigente.
type Verdict struct {
	ID         uuid.UUID
	ReviewerID uuid.UUID
	Handle     string
	Kind       string // person o agent
	Version    int
	Verdict    string
	CommentID  *uuid.UUID // su resumen en la conversación
	At         time.Time
	// Counts dice si hoy vale para la unión (un visto bueno que suma o un «pido cambios» que bloquea); Why, por qué no.
	Counts bool
	Why    string
	why    idioma.Texto // Why en los dos idiomas
	// BySuggestion: se dio por la excepción de quien sugirió (excepcion.go).
	BySuggestion bool
}

// WhyIn es Why en el idioma de ctx; "" si Why está vacío.
func (v Verdict) WhyIn(ctx context.Context) string {
	if v.Why == "" || v.why == (idioma.Texto{}) {
		return v.Why
	}
	return v.why.T(ctx)
}

// sayWhy pone el porqué, en los dos idiomas; el texto cero es que no hay ninguno.
func (v *Verdict) sayWhy(why idioma.Texto) { v.Why, v.why = why.En(idioma.ES), why }

// changesAskedOn es la versión más nueva sobre la que hay cambios pedidos que aún frenan.
func (st ReviewState) changesAskedOn() (version int) {
	for _, v := range st.Standing {
		if v.Counts && v.Verdict == VerdictChanges {
			version = max(version, v.Version)
		}
	}
	return version
}

// ReviewSettings son los ajustes de revisión del proyecto.
type ReviewSettings struct {
	Required      bool // pedir visto bueno para unir
	DismissOnPush bool // el visto bueno cae al entrar una versión nueva
	// MinApprovals son los vistos buenos que pide Required (1 a MaxMinApprovals). Al guardar, 0 deja el que haya.
	MinApprovals int
	// AskOwners: al quedar lista una propuesta se pide sola la revisión a los responsables de CODEOWNERS (pedir_duenos.go).
	AskOwners bool
}

// MaxMinApprovals es lo más que se puede pedir.
const MaxMinApprovals = 6

// Need son los vistos buenos que hacen falta para unir: 0 si no se piden.
func (r ReviewSettings) Need() int {
	if !r.Required {
		return 0
	}
	return max(r.MinApprovals, 1)
}

// ReviewState es cómo va la revisión de una propuesta.
type ReviewState struct {
	ReviewSettings
	Standing  []Verdict // lo vigente de cada persona
	Approvals int       // vistos buenos que cuentan
	Blocking  []string  // quienes bloquean con «pido cambios»
}

// Marcas de ReviewMarks, además de VerdictApprove y VerdictChanges: el visto bueno es de una versión anterior, o solo lo dio
// un agente (que no cuenta como el de una persona).
const (
	MarkApprovedOld = "visto_anterior"
	MarkAgentOnly   = "solo_agente"
)

// AgentOnly dice que el único visto bueno vigente es de agentes: la propuesta sigue sin revisar por una persona.
func (r ReviewState) AgentOnly() bool {
	agent := false
	for _, v := range r.Standing {
		if v.Verdict != VerdictApprove {
			continue
		}
		if v.Kind != "agent" {
			return false
		}
		agent = true
	}
	return agent
}

// Outdated dice que todos los vistos buenos que cuentan son de antes de la versión rev.
func (r ReviewState) Outdated(rev int) bool {
	for _, v := range r.Standing {
		if v.Verdict == VerdictApprove && v.Counts && v.Version >= rev {
			return false
		}
	}
	return r.Approvals > 0
}

// Missing dice por qué los veredictos no dejan unir; "" si dejan. auto es la unión «cuando pase», que un «pido cambios» frena
// aunque el proyecto no exija visto bueno.
func (r ReviewState) Missing(auto bool) string {
	return r.MissingIn(idioma.Con(context.Background(), "es"), auto)
}

// MissingIn es Missing en el idioma de ctx.
func (r ReviewState) MissingIn(ctx context.Context, auto bool) string {
	if why := r.vetoed(ctx, auto); why != "" {
		return why
	}
	return r.unapproved(ctx)
}

// AwaitsApproval dice que lo único que falta son vistos buenos: la unión pedida los espera.
func (r ReviewState) AwaitsApproval() bool {
	es := context.Background()
	return r.vetoed(es, true) == "" && r.unapproved(es) != ""
}

// vetoed es la parte de Missing que son los cambios pedidos.
func (r ReviewState) vetoed(ctx context.Context, auto bool) string {
	if len(r.Blocking) > 0 && (r.Required || auto) {
		who := make([]string, len(r.Blocking))
		for i, h := range r.Blocking {
			who[i] = "@" + h
		}
		return textos.RevisionTroncoCambiosPedidosEsperan.T(ctx, strings.Join(who, ", "))
	}
	return ""
}

// unapproved es la parte de Missing que es el visto bueno exigido.
func (r ReviewState) unapproved(ctx context.Context) string {
	if need := r.Need(); need > 1 && r.Approvals < need {
		return textos.RevisionTroncoFaltanVistos.T(ctx, r.Approvals, need)
	} else if r.Approvals < need {
		return textos.RevisionTroncoFaltaVisto.T(ctx)
	}
	return ""
}

// ProjectReviewSettings lee los ajustes de revisión propios del proyecto, sin lo de la organización; sin fila, los dos
// apagados y un visto bueno. Es lo que se edita; lo que rige es ReviewSettings (veredictos_org.go).
func (s *Service) ProjectReviewSettings(ctx context.Context, p store.Project) (ReviewSettings, error) {
	r, err := s.q.GetProposalSettings(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReviewSettings{MinApprovals: 1}, nil
	}
	if err != nil {
		return ReviewSettings{}, err
	}
	return ReviewSettings{Required: r.ReviewRequired, DismissOnPush: r.ReviewDismissOnPush, MinApprovals: int(r.ReviewMin), AskOwners: r.ReviewAskOwners}, nil
}

// ErrAgentRelaxReview: un agente intentó apagar un ajuste de revisión (SaveReviewSettings).
var ErrAgentRelaxReview = idioma.NuevoError(textos.RevisionTroncoAgenteNoRelajaRevision)

// ErrAgentOwnersRule: un agente intentó encender o apagar «pedir revisión a los responsables» (SaveReviewSettings).
var ErrAgentOwnersRule = idioma.NuevoError(textos.RevisionTroncoAgenteNoTocaResponsables)

// SaveReviewSettings guarda los ajustes de revisión. Un agente solo puede endurecerlos (ErrAgentRelaxReview): apagarlos sería
// quitarse de en medio la revisión. La regla vale para todas las rutas.
func (s *Service) SaveReviewSettings(ctx context.Context, p store.Project, u store.User, in ReviewSettings) error {
	if err := s.still(ctx, u.ID, authz.ProjectSettings, authz.ProjectRes(p)); err != nil {
		return err
	}
	if p.ArchivedAt.Valid {
		return diTexto(textos.RevisionTroncoArchivadoSinCambios)
	}
	if in.MinApprovals < 0 || in.MinApprovals > MaxMinApprovals {
		return campoerr.Con(diTexto1(textos.RevisionTroncoVistosRango, MaxMinApprovals), campoerr.Dato{Field: "review_min", Min: 1, Max: MaxMinApprovals})
	}
	agent := actorFor(ctx, u).Kind == "agent"
	return s.inTx(ctx, func(tx context.Context, q store.Querier) error {
		// Con la fila del proyecto tomada, lo que una persona enciende a la vez no lo pisa el guardado de un agente.
		if _, err := q.LockProjectVisibility(tx, p.ID); err != nil {
			return err
		}
		cur, err := q.GetProposalSettings(tx, p.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		have := max(int(cur.ReviewMin), 1)
		want := in.MinApprovals
		if want == 0 {
			want = have
		}
		if agent && ((cur.ReviewRequired && !in.Required) || (cur.ReviewDismissOnPush && !in.DismissOnPush) || want < have) {
			return ErrAgentRelaxReview
		}
		if agent && cur.ReviewAskOwners != in.AskOwners {
			return ErrAgentOwnersRule
		}
		if err := q.UpsertProposalReviewSettings(tx, store.UpsertProposalReviewSettingsParams{ProjectID: p.ID, ReviewRequired: in.Required, ReviewDismissOnPush: in.DismissOnPush, ReviewMin: int32(want), ReviewAskOwners: in.AskOwners}); err != nil {
			return err
		}
		ev := audit.Event{OrgID: &p.OrgID, Action: audit.ProposalReviewSettings, ResourceKind: "project", ResourceID: p.Slug, IP: audit.IPFrom(ctx),
			Detail: map[string]any{"proyecto": p.Slug, "exigir": in.Required, "caducar": in.DismissOnPush, "vistos": want, "responsables": in.AskOwners}}.By(actorFor(ctx, u))
		return audit.Write(tx, q, ev)
	})
}

// ReviewRelation dice qué es reviewer respecto de pr: own, que la propuso o responde por el agente que la propuso (solo puede
// comentar); related, que puso algo en ella por sí, por su responsable o por un agente de cualquiera de los dos (no da el visto
// bueno). Lo propio es también related.
func (s *Service) ReviewRelation(ctx context.Context, p store.Project, reviewer store.User, pr Proposal) (own, related bool, err error) {
	own, err = approvals.ActsForAuthor(ctx, s.q, reviewer.ID, pr.Author.ID)
	if err != nil || own {
		return own, own, err
	}
	ap := &approvals.Service{Q: s.q}
	related, err = ap.OwnProposal(ctx, p, authz.ActorOf(reviewer), pr.Number)
	if err != nil || related || reviewer.Kind != "agent" {
		return false, related, err
	}
	if id := reviewer.ResponsibleUserID; id != nil { // su responsable y los demás agentes de su responsable
		related, err = approvals.ActsForAuthor(ctx, s.q, *id, pr.Author.ID)
		if err != nil || related {
			return false, related, err
		}
		boss, err := s.q.GetUser(ctx, *id)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, false, nil
		}
		if err != nil {
			return false, false, err
		}
		related, err = ap.OwnProposal(ctx, p, authz.ActorOf(boss), pr.Number)
		return false, related, err
	}
	if org := reviewer.ResponsibleOrgID; org != nil && pr.Author.ID != uuid.Nil { // los agentes de una misma organización
		author, err := s.q.GetUser(ctx, pr.Author.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, false, nil
		}
		if err != nil {
			return false, false, err
		}
		related = author.Kind == "agent" && author.ResponsibleOrgID != nil && *author.ResponsibleOrgID == *org
	}
	return false, related, nil
}

// weigh dice si v vale hoy para la unión y, si no, por qué.
func (s *Service) weigh(ctx context.Context, p store.Project, pr Proposal, set ReviewSettings, v store.ListLatestProposalVerdictsRow) (bool, idioma.Texto, error) {
	var none idioma.Texto
	if v.Verdict == VerdictApprove && set.DismissOnPush && int(v.Rev) < pr.Rev {
		return false, textos.RevisionTroncoVistoVersionAnterior, nil
	}
	why, err := s.counts(ctx, p, v)
	if err != nil || why != none {
		return false, why, err
	}
	if v.Verdict == VerdictApprove {
		if v.Kind == "agent" { // se ve, pero no vale por el de una persona (como en los @N)
			return false, textos.RevisionTroncoVistoDeAgente, nil
		}
		u, err := s.q.GetUser(ctx, v.ReviewerID)
		if err != nil {
			return false, none, err
		}
		related, err := s.verdictBlocked(ctx, p, u, pr, v.BySuggestion)
		if err != nil {
			return false, none, err
		}
		if related {
			return false, textos.RevisionTroncoVistoPusoAlgo, nil
		}
	}
	return true, none, nil
}

// counts dice por qué quien dio v no pesa hoy en la unión; "" si pesa. No depende de la propuesta.
func (s *Service) counts(ctx context.Context, p store.Project, v store.ListLatestProposalVerdictsRow) (idioma.Texto, error) {
	var none idioma.Texto
	u, actor, why, err := s.reviewer(ctx, v)
	if err != nil || why != none {
		return why, err
	}
	return s.mayApprove(ctx, p, u, actor)
}

// mayApprove dice por qué el visto bueno de u, con el alcance de actor, no pesa hoy en la unión; "" si pesa.
func (s *Service) mayApprove(ctx context.Context, p store.Project, u store.User, actor authz.Actor) (idioma.Texto, error) {
	var none idioma.Texto
	if s.community != nil {
		blocked, err := s.community.BlockedInProject(ctx, p.ID, u)
		if err != nil {
			return none, err
		}
		if blocked {
			return textos.RevisionTroncoVistoBloqueadoProyecto, nil
		}
		if err := s.community.CheckOrgBlock(ctx, p, u); community.IsUser(err) {
			return textos.RevisionTroncoVistoBloqueadoOrg, nil
		} else if err != nil {
			return none, err
		}
	}
	cannot := textos.RevisionTroncoVistoNoPuedeUnir
	if s.access == nil {
		return cannot, nil
	}
	// Sin la sesión ni el origen de la petición en curso, que son de quien une o mira, no de quien opinó.
	d, err := s.access.Decide(authz.WithoutSession(authz.WithoutOrigin(ctx)), actor, authz.ProjectLand, authz.ProjectRes(p))
	if err != nil {
		return none, err
	}
	if !d.Allowed {
		return cannot, nil
	}
	return none, nil
}

// markRelatedVerdicts apunta, tras una versión nueva, qué vistos buenos vigentes son ya de quien puso algo en la propuesta.
// Si no se puede, solo la lista lo enseña de más: la unión lo comprueba por su cuenta (weigh).
func (s *Service) markRelatedVerdicts(ctx context.Context, p store.Project, number int) {
	err := func() error {
		pr, err := s.Get(ctx, p, number)
		if err != nil {
			return err
		}
		rows, err := s.latestVerdicts(ctx, p, pr.ID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.ClosedAt.Valid || r.Related || r.Verdict != VerdictApprove {
				continue
			}
			u, err := s.q.GetUser(ctx, r.ReviewerID)
			if err != nil {
				return err
			}
			related, err := s.verdictBlocked(ctx, p, u, pr, r.BySuggestion)
			if err != nil {
				return err
			}
			if related {
				if err := s.q.MarkProposalVerdictRelated(ctx, r.ID); err != nil {
					return err
				}
			}
		}
		return nil
	}()
	if err != nil {
		slog.Warn("propuestas: no se pudo apuntar quién puso algo tras su visto bueno", "proyecto", p.Slug, "propuesta", number, "error", err)
	}
}

// reviewer lee quién opinó y con qué alcance se mira hoy su veredicto. why dice que ya no vale.
func (s *Service) reviewer(ctx context.Context, v store.ListLatestProposalVerdictsRow) (store.User, authz.Actor, idioma.Texto, error) {
	var none idioma.Texto
	u, err := s.q.GetUser(ctx, v.ReviewerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, authz.Actor{}, textos.RevisionTroncoVistoSinCuenta, nil
	}
	if err != nil {
		return u, authz.Actor{}, none, err
	}
	if u.DisabledAt.Valid {
		return u, authz.Actor{}, textos.RevisionTroncoVistoCuentaDesactivada, nil
	}
	if v.Limited {
		return u, authz.Actor{}, textos.RevisionTroncoVistoCredencialLimitada, nil
	}
	actor := authz.ActorOf(u)
	if v.TokenID != nil {
		tok, err := s.q.GetToken(ctx, *v.TokenID)
		switch {
		case errors.Is(err, pgx.ErrNoRows): // una aplicación conectada o de CI: su alcance se miró al opinar (Limited)
		case err != nil:
			return u, actor, none, err
		case tok.UserID != u.ID || tok.RevokedAt.Valid:
			return u, actor, textos.RevisionTroncoVistoTokenRevocado, nil
		default:
			actor = actor.WithToken(tokens.ScopeOf(tok))
		}
	}
	return u, actor, none, nil
}

func verdictOf(v store.ListLatestProposalVerdictsRow) Verdict {
	return Verdict{ID: v.ID, ReviewerID: v.ReviewerID, Handle: v.Handle, Kind: v.Kind, Version: int(v.Rev), Verdict: v.Verdict, CommentID: v.CommentID, At: v.CreatedAt.Time,
		BySuggestion: v.BySuggestion}
}

func (s *Service) latestVerdicts(ctx context.Context, p store.Project, ids ...uuid.UUID) ([]store.ListLatestProposalVerdictsRow, error) {
	return s.q.ListLatestProposalVerdicts(ctx, store.ListLatestProposalVerdictsParams{ProjectID: p.ID, ProposalIds: ids})
}

// ReviewState es lo vigente de la revisión de pr. En una propuesta que ya no está abierta no se mira qué contaría.
func (s *Service) ReviewState(ctx context.Context, p store.Project, pr Proposal) (ReviewState, error) {
	var st ReviewState
	set, err := s.ReviewSettings(ctx, p)
	if err != nil {
		return st, err
	}
	st.ReviewSettings = set
	rows, err := s.latestVerdicts(ctx, p, pr.ID)
	if err != nil {
		return st, err
	}
	for _, r := range rows {
		if r.ClosedAt.Valid {
			continue
		}
		v := verdictOf(r)
		if pr.State == StateOpen {
			var why idioma.Texto
			if v.Counts, why, err = s.weigh(ctx, p, pr, set, r); err != nil {
				return st, err
			}
			v.sayWhy(why)
		}
		// Uno por la excepción que ya no vale no se presenta como tal: abierta, el que hoy cuenta; unida, el que valía al unir.
		switch pr.State {
		case StateOpen:
			v.BySuggestion = v.BySuggestion && v.Counts
		case StateMerged:
			v.BySuggestion = v.BySuggestion && slices.Contains(pr.MergedBySuggester, v.ReviewerID)
		default:
			v.BySuggestion = v.BySuggestion && !(set.DismissOnPush && v.Version < pr.Rev)
		}
		switch {
		case v.Counts && v.Verdict == VerdictApprove:
			st.Approvals++
		case v.Counts && v.Verdict == VerdictChanges:
			st.Blocking = append(st.Blocking, v.Handle)
		}
		st.Standing = append(st.Standing, v)
	}
	return st, nil
}

// ReviewMarks dice cómo va cada propuesta abierta de list: VerdictChanges, VerdictApprove o nada. Para las listas: los
// veredictos salen de una consulta y el permiso y los bloqueos se miran una vez por persona y credencial. Quién puso algo en la
// propuesta no se mira fila a fila: al opinar se rechaza y después lo apunta markRelatedVerdicts (related). list tiene que ser lo
// que quien mira ya puede ver.
func (s *Service) ReviewMarks(ctx context.Context, p store.Project, list []Proposal) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	open := map[uuid.UUID]Proposal{}
	ids := make([]uuid.UUID, 0, len(list))
	for _, pr := range list {
		if pr.State == StateOpen {
			open[pr.ID] = pr
			ids = append(ids, pr.ID)
		}
	}
	if len(ids) == 0 || s.access == nil {
		return out, nil
	}
	rows, err := s.latestVerdicts(ctx, p, ids...)
	if err != nil || len(rows) == 0 {
		return out, err
	}
	set, err := s.ReviewSettings(ctx, p)
	if err != nil {
		return nil, err
	}
	type credential struct{ reviewer, token uuid.UUID }
	lands := map[credential]bool{}
	goods := map[uuid.UUID]int{} // vistos buenos que cuentan, para los proyectos que piden varios
	for _, r := range rows {
		if r.ClosedAt.Valid {
			continue
		}
		if r.Verdict == VerdictApprove && r.Kind == "agent" {
			if out[r.ProposalID] == "" {
				out[r.ProposalID] = MarkAgentOnly
			}
			continue
		}
		if r.Limited || r.Verdict == VerdictApprove && (r.Related || set.DismissOnPush && int(r.Rev) < open[r.ProposalID].Rev) {
			continue
		}
		key := credential{reviewer: r.ReviewerID}
		if r.TokenID != nil {
			key.token = *r.TokenID
		}
		can, seen := lands[key]
		if !seen {
			why, err := s.counts(ctx, p, r)
			if err != nil {
				return nil, err
			}
			can = why == (idioma.Texto{})
			lands[key] = can
		}
		if can && r.Verdict == VerdictApprove {
			goods[r.ProposalID]++
		}
		if !can || out[r.ProposalID] == VerdictChanges {
			continue
		}
		switch {
		case r.Verdict != VerdictApprove || int(r.Rev) >= open[r.ProposalID].Rev:
			out[r.ProposalID] = r.Verdict
		case out[r.ProposalID] != VerdictApprove:
			out[r.ProposalID] = MarkApprovedOld
		}
	}
	// Con vistos buenos de menos, la lista no la enseña como aprobada.
	for id, mark := range out {
		if mark == VerdictApprove && goods[id] < set.Need() {
			delete(out, id)
		}
	}
	return out, nil
}

// reviewGate niega la unión que los veredictos no dejan. Se llama con el cerrojo de versión puesto. Devuelve los cambios
// pedidos por encima de los que merger une diciendo por qué (unir_encima.go).
func (s *Service) reviewGate(ctx context.Context, p store.Project, merger store.User, pr Proposal, auto bool) ([]Verdict, error) {
	st, err := s.ReviewState(ctx, p, pr)
	if err != nil {
		return nil, err // ante la duda, no se une
	}
	if st.Missing(auto) != "" {
		return nil, decir(func(ctx context.Context) string { return st.MissingIn(ctx, auto) })
	}
	return overridable(ctx, merger, st)
}

func reviewBusy() error { return diTexto(textos.RevisionTroncoRevisionOcupada) }

// SubmitVerdict guarda el veredicto de u sobre la versión que revisó.
func (s *Service) SubmitVerdict(ctx context.Context, p store.Project, u store.User, number int, in VerdictInput) (Verdict, error) {
	body := strings.TrimSpace(in.Body)
	switch {
	case in.Verdict != VerdictApprove && in.Verdict != VerdictChanges && in.Verdict != VerdictComment:
		return Verdict{}, campoerr.Con(diTexto(textos.RevisionTroncoVeredictoElige),
			campoerr.Dato{Field: "verdict", Allowed: []string{VerdictApprove, VerdictChanges, VerdictComment}})
	case in.Version < 1:
		return Verdict{}, diTexto(textos.RevisionTroncoVeredictoFaltaVersion)
	case len(body) > conv.MaxBody:
		return Verdict{}, conv.ErrTooLong
	case len(in.Comments) > conv.MaxReview:
		return Verdict{}, campoerr.Con(diTexto1(textos.RevisionTroncoVeredictoDemasiadosComentarios, conv.MaxReview), campoerr.Dato{Field: "comments", Max: conv.MaxReview})
	}
	if _, err := s.Get(ctx, p, number); err != nil {
		return Verdict{}, err
	}
	if err := s.still(ctx, u.ID, authz.ProjectComment, authz.ProjectRes(p)); err != nil {
		return Verdict{}, err
	}
	if p.ArchivedAt.Valid {
		return Verdict{}, diTexto(textos.RevisionTroncoArchivadoSinGuardar)
	}
	if s.community != nil {
		blocked, err := s.community.BlockedInProject(ctx, p.ID, u)
		if err != nil {
			return Verdict{}, err
		}
		if blocked {
			return Verdict{}, diTexto(textos.RevisionTroncoVeredictoNoPuedesOpinar)
		}
		if err := s.community.Gate(ctx, p, u, community.ActComment); err != nil {
			return Verdict{}, err
		}
	}
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return Verdict{}, err
	}
	// Con el cerrojo de versión: ni otra versión entra mientras se guarda ni una unión pasa por al lado.
	ver := s.versionLock(pr.ID)
	if !ver.LockWithin(2 * time.Second) {
		return Verdict{}, ver.ocupada(reviewBusy())
	}
	defer ver.Unlock()
	if pr, err = s.Get(ctx, p, number); err != nil {
		return Verdict{}, err
	}
	if pr.State != StateOpen {
		return Verdict{}, diTexto(textos.RevisionTroncoNoAbiertaSinGuardar)
	}
	if pr.Rev != in.Version {
		return Verdict{}, s.versionChanged(ctx, pr, in.Version)
	}
	own, related, err := s.ReviewRelation(ctx, p, u, pr)
	if err != nil {
		return Verdict{}, err
	}
	if own && in.Verdict != VerdictComment {
		return Verdict{}, diTexto(textos.RevisionTroncoVeredictoPropio)
	}
	actor := in.Actor
	if actor.ID != u.ID {
		actor = actorFor(ctx, u)
	}
	// La excepción se mira aquí, con el cerrojo de versión puesto (excepcion.go).
	bySuggestion := false
	if related && in.Verdict == VerdictApprove {
		x, err := s.SuggesterException(ctx, p, actor, pr)
		if err != nil {
			return Verdict{}, err
		}
		if !x.Allowed {
			why, err := s.WhyNotYet(ctx, p, actor, x)
			if err != nil {
				return Verdict{}, err
			}
			if why != nil {
				return Verdict{}, decir(why)
			}
			return Verdict{}, diTexto(textos.RevisionTroncoVeredictoImplicado)
		}
		bySuggestion = true
	}
	sub := Subject(s.cp(ctx, p), number)
	if err := s.conv.Writable(ctx, sub); err != nil {
		return Verdict{}, err
	}
	// Los comentarios pendientes de «Empezar revisión» salen con el veredicto y ya dicen algo: con ellos sobra el resumen.
	pending, err := s.conv.PendingCount(ctx, sub, u.ID)
	if err != nil {
		return Verdict{}, err
	}
	pending += len(in.Comments)
	switch {
	case body == "" && pending == 0 && in.Verdict == VerdictChanges:
		return Verdict{}, diTexto(textos.RevisionTroncoVeredictoEscribeCambios)
	case body == "" && pending == 0 && in.Verdict == VerdictComment:
		return Verdict{}, diTexto(textos.RevisionTroncoVeredictoEscribeComentario)
	}
	arg := store.InsertProposalVerdictParams{ProjectID: p.ID, ProposalID: pr.ID, ReviewerID: u.ID, Rev: int32(pr.Rev), Verdict: in.Verdict, BySuggestion: bySuggestion}
	if t := actor.Token; t != nil {
		if t.ID != uuid.Nil {
			id := t.ID
			arg.TokenID = &id
		}
		perms := t.Permissions
		if t.PerProject != nil {
			perms = t.PerProject[p.ID]
		}
		// Después se pesa la cuenta entera: si quien administra opina con una credencial que no lleva el cargo, se mira ahora.
		arg.Limited = !perms[authz.ProjectLand] ||
			actor.Unmarked && s.access != nil && !s.access.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
	}
	// Repetir el mismo visto bueno sobre la misma versión, sin nada que decir, no añade nada. Salvo que el anterior no pesara por
	// la credencial con la que se dio (sin permiso de unir, o revocada) y la de ahora sí: entonces el nuevo lo sustituye.
	if body == "" && pending == 0 {
		rows, err := s.latestVerdicts(ctx, p, pr.ID)
		if err != nil {
			return Verdict{}, err
		}
		for _, r := range rows {
			if r.ReviewerID == u.ID && !r.ClosedAt.Valid && r.Verdict == in.Verdict && int(r.Rev) == pr.Rev {
				replace, err := s.betterCredential(ctx, p, r, arg)
				if err != nil {
					return Verdict{}, err
				}
				if replace {
					break
				}
				v := verdictOf(r)
				var why idioma.Texto
				v.Counts, why, err = s.weigh(ctx, p, pr, ReviewSettings{}, r)
				v.sayWhy(why)
				return v, err
			}
		}
	}
	by := convActor(u)
	var added []uuid.UUID
	if len(in.Comments) > 0 {
		if added, err = s.conv.AddReview(ctx, sub, by, in.Comments); err != nil {
			return Verdict{}, err
		}
	}
	saved := false
	defer func() { // sin veredicto guardado, sus comentarios no quedan como borradores que nadie ve
		if saved {
			return
		}
		for _, id := range added {
			if err := s.conv.DeleteComment(context.WithoutCancel(ctx), id, by); err != nil {
				slog.WarnContext(ctx, "propuestas: quedó un comentario pendiente de un veredicto que no se guardó", "comentario", id, "error", err)
			}
		}
	}()
	var summary store.ConvComment
	var commentID *uuid.UUID
	if body != "" { // el comentario cuenta el cupo, avisa a quien menciona y queda bajo la moderación de la conversación
		if summary, err = s.conv.AddComment(ctx, sub, by, conv.CommentInput{Body: body}); err != nil {
			return Verdict{}, err
		}
		commentID = &summary.ID
	} else if err := s.conv.Charge(ctx, by, p.ID, 0); err != nil {
		return Verdict{}, err
	}
	arg.CommentID = commentID
	ev := audit.Event{OrgID: &p.OrgID, Action: audit.ProposalVerdict, ResourceKind: "project", ResourceID: p.Slug, IP: audit.IPFrom(ctx),
		Detail: map[string]any{"proyecto": p.Slug, "propuesta": number, "version": pr.Rev, "veredicto": in.Verdict}}.By(actor)
	if arg.BySuggestion {
		ev.Detail["por_sugerencia"] = true
	}
	var row store.ProposalVerdict
	if err := s.inTx(ctx, func(tx context.Context, q store.Querier) error {
		var err error
		if row, err = q.InsertProposalVerdict(tx, arg); err != nil {
			return err
		}
		return audit.Write(tx, q, ev)
	}); err != nil {
		return Verdict{}, err
	}
	saved = true
	// Los comentarios pendientes de esta persona salen con el veredicto (conv/lote.go), y el aviso es uno solo: el de tellVerdict.
	var sent []store.ConvComment
	if _, err := s.conv.PublishPending(ctx, sub, by, conv.Batch{State: "comment", Sent: &sent}); err != nil {
		return Verdict{}, err
	}
	if summary.ID == uuid.Nil && len(sent) > 0 {
		summary = sent[0]
	}
	_ = s.conv.RecordEvent(ctx, sub, by, "proposal_verdict", map[string]any{"verdict": in.Verdict, "version": pr.Rev})
	seen := store.ListLatestProposalVerdictsRow{ID: row.ID, ProposalID: pr.ID, ReviewerID: u.ID, Handle: u.Handle, Kind: u.Kind, Rev: row.Rev,
		Verdict: row.Verdict, CommentID: row.CommentID, TokenID: row.TokenID, Limited: row.Limited, CreatedAt: row.CreatedAt, BySuggestion: row.BySuggestion}
	v := verdictOf(seen)
	if in.Verdict != VerdictComment {
		set, err := s.ReviewSettings(ctx, p)
		if err != nil {
			return v, err
		}
		var why idioma.Texto
		if v.Counts, why, err = s.weigh(ctx, p, pr, set, seen); err != nil {
			return v, err
		}
		v.sayWhy(why)
	}
	if v.Counts && v.Verdict == VerdictChanges { // quien puede unir pide cambios: no se une sola
		s.autoOff(ctx, p, pr.ID, says1(textos.UnionAutoMotivoPideCambios, u.Handle), &u.ID)
	}
	s.tellVerdict(ctx, p, pr, u, v, summary)
	s.closeAsk(ctx, p, int32(number), u.ID)
	s.changed(p, number)
	if v.Verdict == VerdictApprove { // puede ser lo último que esperaba la unión pedida
		s.kickAutoMerge(ctx, p, number)
	}
	return v, nil
}

// betterCredential dice si old no pesa en la unión y el mismo veredicto, dado con la credencial de now, sí.
func (s *Service) betterCredential(ctx context.Context, p store.Project, old store.ListLatestProposalVerdictsRow, now store.InsertProposalVerdictParams) (bool, error) {
	var none idioma.Texto
	why, err := s.counts(ctx, p, old)
	if err != nil || why == none {
		return false, err
	}
	old.TokenID, old.Limited = now.TokenID, now.Limited
	why, err = s.counts(ctx, p, old)
	return why == none, err
}

// standingVerdict es el veredicto vigente de reviewer en pr; false si no tiene.
func (s *Service) standingVerdict(ctx context.Context, p store.Project, pr Proposal, reviewer uuid.UUID) (store.ListLatestProposalVerdictsRow, bool, error) {
	rows, err := s.latestVerdicts(ctx, p, pr.ID)
	if err != nil {
		return store.ListLatestProposalVerdictsRow{}, false, err
	}
	for _, r := range rows {
		if r.ReviewerID == reviewer && !r.ClosedAt.Valid {
			return r, true, nil
		}
	}
	return store.ListLatestProposalVerdictsRow{}, false, nil
}

// closeVerdict toma el cerrojo de versión, relee la propuesta y cierra el veredicto que diga pick.
func (s *Service) closeVerdict(ctx context.Context, p store.Project, number int, u store.User, reason string,
	pick func(context.Context, Proposal) (store.ListLatestProposalVerdictsRow, error), ev audit.Event) (Proposal, store.ListLatestProposalVerdictsRow, error) {
	var none store.ListLatestProposalVerdictsRow
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return pr, none, err
	}
	if p.ArchivedAt.Valid {
		return pr, none, diTexto(textos.RevisionTroncoArchivadoSinCambios)
	}
	ver := s.versionLock(pr.ID)
	if !ver.LockWithin(2 * time.Second) {
		return pr, none, ver.ocupada(reviewBusy())
	}
	defer ver.Unlock()
	if pr, err = s.Get(ctx, p, number); err != nil {
		return pr, none, err
	}
	if pr.State != StateOpen {
		return pr, none, diTexto(textos.RevisionTroncoNoAbiertaSinCambios)
	}
	v, err := pick(ctx, pr)
	if err != nil {
		return pr, none, err
	}
	ev.OrgID, ev.ResourceKind, ev.ResourceID, ev.IP = &p.OrgID, "project", p.Slug, audit.IPFrom(ctx)
	ev.Detail = map[string]any{"proyecto": p.Slug, "propuesta": number, "version": int(v.Rev), "veredicto": v.Verdict, "de": v.Handle}
	if reason != "" {
		ev.Detail["motivo"] = reason
	}
	ev = ev.By(actorFor(ctx, u))
	err = s.inTx(ctx, func(tx context.Context, q store.Querier) error {
		n, err := q.CloseProposalVerdict(tx, store.CloseProposalVerdictParams{ProposalID: pr.ID, ID: v.ID, ClosedBy: u.ID, ClosedReason: reason})
		if err != nil {
			return err
		}
		if n == 0 {
			return diTexto(textos.RevisionTroncoVeredictoNoVigente)
		}
		return audit.Write(tx, q, ev)
	})
	return pr, v, err
}

// WithdrawVerdict retira el veredicto vigente de u.
func (s *Service) WithdrawVerdict(ctx context.Context, p store.Project, u store.User, number int) error {
	if err := s.still(ctx, u.ID, authz.ProjectComment, authz.ProjectRes(p)); err != nil {
		return err
	}
	_, v, err := s.closeVerdict(ctx, p, number, u, "", func(ctx context.Context, pr Proposal) (store.ListLatestProposalVerdictsRow, error) {
		v, ok, err := s.standingVerdict(ctx, p, pr, u.ID)
		if err == nil && !ok {
			err = diTexto(textos.RevisionTroncoVeredictoSinVigente)
		}
		return v, err
	}, audit.Event{Action: audit.ProposalVerdictWithdrawn})
	if err != nil {
		return err
	}
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), convActor(u), "proposal_verdict_withdrawn", map[string]any{"version": int(v.Rev)})
	s.changed(p, number)
	return nil
}

// DismissVerdict descarta, con motivo, el veredicto vigente de otra persona. Solo una persona que mantiene el proyecto.
func (s *Service) DismissVerdict(ctx context.Context, p store.Project, u store.User, number int, id uuid.UUID, reason string) error {
	reason = strings.Join(strings.Fields(reason), " ")
	switch {
	case u.Kind == "agent":
		return diTexto(textos.RevisionTroncoDescartarSoloPersona)
	case reason == "":
		return diTexto(textos.RevisionTroncoDescartarPorQue)
	case utf8.RuneCountInString(reason) > MaxDismissReason:
		return campoerr.Con(diTexto1(textos.RevisionTroncoDescartarMotivoLargo, MaxDismissReason), campoerr.Dato{Field: "reason", Max: MaxDismissReason})
	}
	if err := s.still(ctx, u.ID, authz.ProjectSettings, authz.ProjectRes(p)); err != nil {
		return err
	}
	_, v, err := s.closeVerdict(ctx, p, number, u, reason, func(ctx context.Context, pr Proposal) (store.ListLatestProposalVerdictsRow, error) {
		var none store.ListLatestProposalVerdictsRow
		row, err := s.q.GetProposalVerdict(ctx, store.GetProposalVerdictParams{ProposalID: pr.ID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return none, ErrNotFound
		}
		if err != nil {
			return none, err
		}
		if row.ReviewerID == u.ID {
			return none, diTexto(textos.RevisionTroncoDescartarPropio)
		}
		v, ok, err := s.standingVerdict(ctx, p, pr, row.ReviewerID)
		if err == nil && (!ok || v.ID != id) {
			err = diTexto(textos.RevisionTroncoVeredictoNoVigente)
		}
		return v, err
	}, audit.Event{Action: audit.ProposalVerdictDismissed})
	if err != nil {
		return err
	}
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), convActor(u), "proposal_verdict_dismissed",
		map[string]any{"who": "@" + v.Handle, "version": int(v.Rev), "reason": reason})
	s.tellDismissed(ctx, p, number, u, v)
	s.changed(p, number)
	return nil
}

// tellVerdict es el único sitio desde el que se avisa de un veredicto. «Solo comentario» se avisa como el comentario que es
// (NotifyComment, que ya llega a quien sigue la propuesta); un visto bueno o un «pido cambios», con su propio aviso a quien
// propuso y a quien la sigue (seguidores.go). Nadie recibe los dos. summary es el comentario del resumen, vacío si no lo hay.
func (s *Service) tellVerdict(ctx context.Context, p store.Project, pr Proposal, by store.User, v Verdict, summary store.ConvComment) {
	kind := FollowApproved
	switch v.Verdict {
	case VerdictComment:
		s.NotifyComment(ctx, p, pr, by, summary)
		return
	case VerdictChanges:
		kind = FollowChangesRequested
	}
	told := s.tellVerdictAuthor(ctx, p, pr, by, v, summary)
	// Sin el corte de la petición: el veredicto ya está guardado.
	if err := s.NotifyFollowers(context.WithoutCancel(ctx), p, pr.Number, convActor(by), kind, told...); err != nil {
		slog.Warn("propuestas: no se pudo avisar del veredicto a quienes siguen la propuesta", "proyecto", p.Slug, "propuesta", pr.Number, "error", err)
	}
}

// tellVerdictAuthor avisa a quien propuso de un visto bueno o de cambios pedidos. Devuelve a quién avisó.
func (s *Service) tellVerdictAuthor(ctx context.Context, p store.Project, pr Proposal, by store.User, v Verdict, summary store.ConvComment) []uuid.UUID {
	if s.hub == nil {
		return nil
	}
	row, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(pr.Number)})
	if err != nil {
		return nil
	}
	t, ok := recipientOf(row)
	if !ok || t == by.ID || row.AuthorID != nil && *row.AuthorID == by.ID || s.muted(ctx, p, pr.Number, t) {
		return nil
	}
	title := textos.RevisionTroncoAvisoVistoBueno
	if v.Verdict == VerdictChanges {
		title = textos.RevisionTroncoAvisoPideCambios
	}
	ev := notify.Event{
		Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{t}, Actor: by.Handle, Subject: subjectOf(row.Number),
		Title: title.T(s.languageOf(ctx, t), by.Handle, row.Number, row.Title), Href: s.Href(ctx, p, int(row.Number)),
		// «veredicto»: un comentario posterior no se suma a este aviso, que lo taparía.
		Key: fmt.Sprintf("propuesta:%s:%d:veredicto:%s", p.ID, row.Number, v.ID), Data: map[string]any{"number": row.Number, "veredicto": v.Verdict},
		Except: []uuid.UUID{by.ID}, Mail: notify.CatReview,
	}
	if v.CommentID != nil {
		// El enlace y la clave acaban como los de un comentario: al eliminar el resumen, sus copias se van con él.
		ev.Href += "#c-" + v.CommentID.String()
		ev.Key = fmt.Sprintf("propuesta:%s:%d:veredicto:comentario:%s", p.ID, row.Number, v.CommentID)
		ev.Body = excerpt(summary.Body, 200)
	}
	mail, text, err := s.conv.Allowance(ctx, by.ID, t, p.ID)
	if err != nil {
		return nil
	}
	if !mail {
		ev.Mail = ""
	}
	if !text {
		ev.Body = ""
	}
	s.publish(ctx, &by.ID, ev)
	return []uuid.UUID{t}
}

// tellDismissed avisa a quien opinó de que su veredicto se descartó.
func (s *Service) tellDismissed(ctx context.Context, p store.Project, number int, by store.User, v store.ListLatestProposalVerdictsRow) {
	if s.hub == nil {
		return
	}
	row, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(number)})
	if err != nil {
		return
	}
	to := s.answersFor(ctx, v.ReviewerID)
	s.publish(ctx, &by.ID, notify.Event{
		Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{to}, Actor: by.Handle,
		Subject: subjectOf(row.Number), Title: textos.RevisionTroncoAvisoVeredictoDescartado.T(s.languageOf(ctx, to), by.Handle, row.Number, row.Title),
		Href: s.Href(ctx, p, number), Key: fmt.Sprintf("propuesta:%s:%d:veredicto-descartado:%s", p.ID, row.Number, v.ID),
		Data: map[string]any{"number": row.Number}, Except: []uuid.UUID{by.ID}, Mail: notify.CatReview,
	})
}
