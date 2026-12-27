package proposals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Una unión que una zona protegida retuvo entra en el tronco en el mismo momento en que se aprueba, y desde que se pulsó «Unir»
// pueden haber pedido cambios, quitado un permiso o abierto un hilo. Antes de aprobarla se vuelve a preguntar todo con las mismas
// funciones que al unir (BeforeApproval, el approvals.Gate), y con los cerrojos de la unión puestos hasta que jig contesta.

// heldHowKey lleva de MergeSeen a markPending con qué se pulsó «Unir»; heldTrunkKey, el tronco corto que se injertó.
type (
	heldHowKey   struct{}
	heldTrunkKey struct{}
)

type heldHow struct {
	token   *authz.TokenScope // la credencial, si la petición vino con una
	session []byte            // el hash de la sesión web, si no
	over    []uuid.UUID       // los «pido cambios» que cubría el motivo que se dio
}

// heldContext anota en ctx con qué está uniendo merger, por si una zona retiene la unión.
func heldContext(ctx context.Context, merger store.User, over []Verdict) context.Context {
	var how heldHow
	if a, ok := authz.ActorFrom(ctx); ok && a.ID == merger.ID && a.Token != nil {
		t := *a.Token
		how.token = &t
	} else {
		how.session = authz.SessionHashFrom(ctx)
	}
	for _, v := range over {
		how.over = append(how.over, v.ID)
	}
	return context.WithValue(ctx, heldHowKey{}, how)
}

func heldOnTrunk(ctx context.Context, trunk string) context.Context {
	return context.WithValue(ctx, heldTrunkKey{}, trunk)
}

// saveHeld apunta con qué se pulsó la unión que queda esperando approval.
func (s *Service) saveHeld(ctx context.Context, p store.Project, number int, approval string) error {
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	how, _ := ctx.Value(heldHowKey{}).(heldHow)
	arg := store.UpsertProposalHeldMergeParams{ProposalID: pr.ID, ProjectID: p.ID, Approval: approval, Rev: int32(pr.Rev), Overridden: append([]uuid.UUID{}, how.over...)}
	arg.Trunk, _ = ctx.Value(heldTrunkKey{}).(string)
	if row, ok := autoRow(ctx); ok { // «Unir cuando pase»: su petición ya dice con qué, y se quita al quedar retenida
		arg.Auto, arg.TokenID, arg.SessionID = true, row.TokenID, row.SessionID
		if row.GrantID != nil { // su token de acceso no está entre los tokens: va la autorización y a qué llegaba
			arg.TokenID, arg.GrantID, arg.AppScope = nil, row.GrantID, row.AppScope
		}
		return s.q.UpsertProposalHeldMerge(ctx, arg)
	}
	if how.session != nil {
		id, err := s.q.GetSessionID(ctx, how.session)
		switch {
		case err == nil:
			arg.SessionID = &id
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
	}
	if how.token != nil {
		if err := s.noteCredential(ctx, &arg, *how.token); err != nil {
			return err
		}
	}
	return s.q.UpsertProposalHeldMerge(ctx, arg)
}

// noteCredential: un token personal o de agente se vuelve a leer al aprobar. El de una aplicación conectada o de CI caduca en
// minutos: se apunta el alcance que tenía y lo que de él se puede revocar (el permiso de la aplicación, la política de CI).
func (s *Service) noteCredential(ctx context.Context, arg *store.UpsertProposalHeldMergeParams, t authz.TokenScope) error {
	switch _, err := s.q.GetToken(ctx, t.ID); {
	case err == nil:
		arg.TokenID = &t.ID
		return nil
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	m := rls.Maintenance(ctx, "unión retenida: de qué credencial salió") // idioma: no (motivo interno)
	grant, err := s.q.GetOAuthGrantOfToken(m, t.ID)
	switch {
	case err == nil:
		arg.GrantID = &grant
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	default:
		switch _, err := s.q.GetTrustPolicyForToken(m, t.ID); {
		case err == nil:
			arg.PolicyID = &t.ID
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
	}
	arg.AppScope, err = json.Marshal(t)
	return err
}

// BeforeApproval es el approvals.Gate de las uniones: dice si lo retenido en a todavía puede entrar. Lo que no es la unión de
// una propuesta pasa sin más.
func (s *Service) BeforeApproval(ctx context.Context, p store.Project, a jigd.Approval) (approvals.Recheck, error) {
	var none approvals.Recheck
	if t := jigd.TrunkOf(ctx); t != "" && t != jigd.Principal { // las propuestas entran en principal
		return none, nil
	}
	number, err := s.proposalWaiting(ctx, p, a)
	if err != nil || number == 0 {
		return none, err
	}
	pr, err := s.Get(ctx, p, number)
	if errors.Is(err, ErrNotFound) {
		return none, nil
	} else if err != nil {
		return none, err
	}
	// Como al unir: la memoria antes que los cerrojos, y los dos, en el mismo orden.
	mctx, free, err := s.reserveMerge(ctx, pr)
	var busy *tope.MemoryError
	if errors.As(err, &busy) {
		return none, approvals.ErrBusy
	} else if err != nil {
		return none, err
	}
	mu := s.lockFor(pr.ID)
	if !mu.LockWithin(mergeLockWait) {
		free()
		return none, approvals.ErrBusy
	}
	ver := s.versionLock(pr.ID)
	if !ver.LockWithin(mergeLockWait) {
		mu.Unlock()
		free()
		return none, approvals.ErrBusy
	}
	release := func() {
		ver.Unlock()
		mu.Unlock()
		free()
	}
	row, why, err := s.heldWhy(mctx, p, number, a.ID)
	if err != nil {
		release()
		return none, err
	}
	out := approvals.Recheck{Why: why, Release: release}
	if why != "" {
		out.Refused = func(ctx context.Context) { s.refuseHeld(ctx, p, row, a.ID, why) }
	}
	return out, nil
}

// proposalWaiting es la propuesta de cuya unión sale a; 0 si no sale de ninguna.
func (s *Service) proposalWaiting(ctx context.Context, p store.Project, a jigd.Approval) (int, error) {
	rows, err := s.q.ListPendingProposals(ctx, p.ID)
	if err != nil {
		return 0, err
	}
	for _, r := range rows {
		if r.PendingApproval != nil && *r.PendingApproval == a.ID {
			return int(r.Number), nil
		}
	}
	// Sin anotar todavía (la unión sigue en marcha) o no se pudo anotar: la nombra el motivo que jighub pone al unir.
	for _, n := range approvals.ProposalsNamed(a.Motive) {
		r, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: n})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return 0, err
		}
		if r.State != StateMerged {
			return int(n), nil
		}
	}
	return 0, nil
}

// heldWhy, con los cerrojos puestos, dice por qué la unión de la propuesta number retenida en approval ya no puede entrar; ""
// si puede.
func (s *Service) heldWhy(ctx context.Context, p store.Project, number int, approval string) (store.Proposal, string, error) {
	var none store.Proposal
	p, err := s.q.GetProjectByID(ctx, p.ID)
	if err != nil {
		return none, "", err
	}
	row, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(number)})
	if err != nil {
		return none, "", err
	}
	if row.PendingApproval == nil || *row.PendingApproval != approval {
		if row.State == StateMerged {
			return row, "", nil
		}
		return row, fmt.Sprintf("jighub no tiene anotado que la propuesta #%d espere por este cambio, así que no puede volver a comprobar si puede entrar", number), nil // idioma: no (motivo que se guarda)
	}
	if p.ArchivedAt.Valid {
		return row, "el proyecto está archivado: es de solo lectura", nil // idioma: no (motivo que se guarda)
	}
	if row.PendingByID == nil {
		return row, "no consta quién pulsó «Unir»", nil // idioma: no (motivo que se guarda)
	}
	// Sin apunte no hay credencial que volver a mirar y ningún «pido cambios» queda cubierto.
	held, err := s.q.GetProposalHeldMerge(ctx, store.GetProposalHeldMergeParams{ProposalID: row.ID, Approval: approval})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return row, "", err
	}
	// Sin la sesión ni el origen de quien aprueba: se pregunta por quien pulsó «Unir».
	act, merger, lost, err := s.heldRequester(authz.WithoutSession(authz.WithoutOrigin(ctx)), p, *row.PendingByID, held)
	if err != nil {
		return row, "", err
	}
	if lost != "" {
		return row, "quien pulsó «Unir» ya no puede unirla: " + lost, nil // idioma: no (motivo que se guarda)
	}
	why, err := s.stillMergeable(act, p, merger, number, held)
	return row, why, err
}

// heldRequester es autoRequester para quien pulsó «Unir» y quedó retenido: además del token, mira que la aplicación o la política
// de CI con la que vino sigan vivas. Lo que se dejó «cuando pase» desde una aplicación se comprueba como al unirlo solo.
func (s *Service) heldRequester(ctx context.Context, p store.Project, account uuid.UUID, held store.ProposalHeldMerge) (context.Context, store.User, string, error) {
	var none store.User
	if held.Auto && held.GrantID != nil {
		return s.autoRequester(ctx, p, account, autoCred{session: held.SessionID, grant: held.GrantID, scope: held.AppScope})
	}
	m := rls.Maintenance(ctx, "aprobar una unión retenida: la credencial con la que se pidió") // idioma: no (motivo interno)
	var app *authz.TokenScope
	if held.AppScope != nil {
		app = &authz.TokenScope{}
		if err := json.Unmarshal(held.AppScope, app); err != nil {
			return ctx, none, "", err
		}
	}
	if held.GrantID != nil {
		g, err := s.q.GetOAuthGrant(m, *held.GrantID)
		switch {
		case errors.Is(err, pgx.ErrNoRows) || err == nil && g.RevokedAt.Valid:
			return ctx, none, "la aplicación conectada con la que se pidió ya no tiene acceso", nil // idioma: no (motivo que se guarda)
		case err != nil:
			return ctx, none, "", err
		}
	}
	if held.PolicyID != nil {
		switch _, err := s.q.GetTrustPolicyForToken(m, *held.PolicyID); {
		case errors.Is(err, pgx.ErrNoRows):
			return ctx, none, "la política de CI con la que se pidió ya no está activa", nil // idioma: no (motivo que se guarda)
		case err != nil:
			return ctx, none, "", err
		}
	}
	return s.requester(ctx, p, account, held.TokenID, held.SessionID, app)
}

// refusal convierte una negativa a quien une en el motivo; lo demás sigue siendo un error.
func refusal(err error) (string, error) {
	if IsUserError(err) {
		return err.Error(), nil
	}
	return "", err
}

// stillMergeable repite lo que MergeSeen comprueba antes de unir; "" si todo sigue valiendo. ctx actúa como merger.
func (s *Service) stillMergeable(ctx context.Context, p store.Project, merger store.User, number int, held store.ProposalHeldMerge) (string, error) {
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return "", err
	}
	pr.PendingApproval = "" // es justo lo que se va a aprobar
	rev := int(held.Rev)
	if rev == 0 {
		rev = pr.Rev
	}
	if err := s.mergeable(ctx, pr, rev); err != nil {
		return refusal(err)
	}
	if ctx, err = s.underReview(ctx, p, merger, pr); err != nil {
		return refusal(err)
	}
	if err := s.resolvedGuard(ctx, p, pr.Number); err != nil {
		return refusal(err)
	}
	if err := s.analysisGuard(ctx, p, pr); err != nil {
		return refusal(err)
	}
	if len(held.Overridden) > 0 {
		ctx = WithOverride(ctx, "ya dado") // el motivo está en la conversación; abajo se mira a cuáles cubría // idioma: no (interno)
	}
	over, err := s.reviewGate(ctx, p, merger, pr, held.Auto)
	var asked *ErrChangesRequested
	if errors.As(err, &asked) {
		return "hay cambios pedidos por " + handles(asked.Who) + " desde que se pulsó «Unir»", nil // idioma: no (motivo que se guarda)
	}
	if err != nil {
		return refusal(err)
	}
	var fresh []string
	for _, v := range over {
		if !slices.Contains(held.Overridden, v.ID) {
			fresh = append(fresh, v.Handle)
		}
	}
	if len(fresh) > 0 {
		return "hay cambios pedidos por " + handles(fresh) + " después de que se pulsara «Unir»: el motivo que se dio solo cubre los que había entonces", nil // idioma: no (motivo que se guarda)
	}
	return s.stillVerified(ctx, p, pr, held)
}

// stillVerified: la verificación previa no revirtió ni cambió lo que se injertó y, si se unió sola, sigue en verde.
func (s *Service) stillVerified(ctx context.Context, p store.Project, pr Proposal, held store.ProposalHeldMerge) (string, error) {
	if held.Auto {
		green, why, err := s.autoReady(ctx, p, pr)
		switch {
		case err != nil:
			return "", err
		case why != "":
			return why, nil
		case !green:
			return "la verificación previa ya no está en verde", nil // idioma: no (motivo que se guarda)
		}
	}
	if held.Trunk == "" { // se unió sin tronco corto: no hay nada con qué comparar
		return "", nil
	}
	row, have, err := s.trunkRowOf(ctx, pr.ID)
	if err != nil || !have || row.Name != held.Trunk || row.ClosedAt.Valid || int(row.Rev) != pr.Rev {
		return "", err
	}
	det, err := s.trunkDetail(ctx, p.JigdProject, row.Name)
	switch {
	case jigd.IsNotFound(err):
		return "", nil
	case err != nil:
		return "", err
	case det.IsClosed():
		return "", nil
	}
	bad, _, err := s.trunkDiffers(ctx, p, pr, row, det.Tip)
	switch {
	case errors.Is(err, errTrunkHeavy):
		return "", nil
	case err != nil:
		return refusal(err)
	case len(bad) > 0:
		return trunkMoved(row.Name, pr.Rev, bad).Error(), nil
	}
	return "", nil
}

// refuseHeld deja la propuesta lista para volver a unir cuando lo retenido en id se rechazó al aprobarlo, y dice por qué en la
// conversación y a quien la unió. true si lo anotó.
func (s *Service) refuseHeld(ctx context.Context, p store.Project, row store.Proposal, id, why string) bool {
	if err := s.q.VoidChangeMarks(ctx, store.VoidChangeMarksParams{ProjectID: p.ID, Proposal: row.Number}); err != nil {
		slog.ErrorContext(ctx, "propuestas: no se pudo anular lo que la unión iba a cerrar", "proyecto", p.Slug, "propuesta", row.Number, "error", err)
	}
	data := map[string]any{"approval": id, "message": strings.TrimSuffix(why, ".")}
	if row.PendingApproval == nil || *row.PendingApproval != id { // nunca quedó anotada: solo se cuenta
		if err := s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), int(row.Number)), conv.System, "proposal_merge_blocked", data); err != nil {
			slog.ErrorContext(ctx, "propuestas: no se pudo apuntar por qué no entró", "proyecto", p.Slug, "propuesta", row.Number, "error", err)
			return false
		}
		if to, ok := recipientOf(row); ok {
			s.notifyUsers(ctx, p, row, []uuid.UUID{to}, fmt.Sprintf("La propuesta #%d no entró al aprobarse: %s", row.Number, why), "aprobacion-"+id) // idioma: no (motivo que se guarda)
		}
		return true
	}
	if !s.clearPending(ctx, p, row, id, "proposal_merge_blocked", data, "no entró al aprobarse: "+why) { // idioma: no (motivo que se guarda)
		return false
	}
	s.changed(p, int(row.Number))
	return true
}
