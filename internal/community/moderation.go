package community

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// reasonTexts son el nombre y la ayuda de cada motivo.
var reasonTexts = map[string][2]idioma.Texto{
	"spam":         {textos.ComunidadDominioMotivoSpam, textos.ComunidadDominioMotivoSpamAyuda},
	"abuso":        {textos.ComunidadDominioMotivoAbuso, textos.ComunidadDominioMotivoAbusoAyuda},
	"seguridad":    {textos.ComunidadDominioMotivoSeguridad, textos.ComunidadDominioMotivoSeguridadAyuda},
	"derechos":     {textos.ComunidadDominioMotivoDerechos, textos.ComunidadDominioMotivoDerechosAyuda},
	"suplantacion": {textos.ComunidadDominioMotivoSuplantacion, textos.ComunidadDominioMotivoSuplantacionAyuda},
	"phishing":     {textos.ComunidadDominioMotivoPhishing, textos.ComunidadDominioMotivoPhishingAyuda},
	"otro":         {textos.ComunidadDominioMotivoOtro, textos.ComunidadDominioMotivoOtroAyuda},
}

func reportReason(key string) Reason {
	t := reasonTexts[key]
	return Reason{key, t[0].En(idioma.ES), t[1].En(idioma.ES)}
}

// Motivos de un reporte, en el orden en que se ofrecen.
var ReportReasons = []Reason{
	reportReason("spam"),
	reportReason("abuso"),
	reportReason("seguridad"),
	reportReason("derechos"),
	reportReason("suplantacion"),
	reportReason("phishing"),
	reportReason("otro"),
}

// Reason es un motivo de reporte.
type Reason struct{ Key, Label, Help string }

// ValidReason dice si es uno de los motivos.
func ValidReason(k string) bool {
	for _, r := range ReportReasons {
		if r.Key == k {
			return true
		}
	}
	return false
}

// ReasonLabel es el nombre de un motivo.
func ReasonLabel(k string) string { return ReasonLabelIn(enEspanol, k) }

// ReasonLabelIn es ReasonLabel en el idioma de ctx.
func ReasonLabelIn(ctx context.Context, k string) string {
	for _, r := range ReportReasons {
		if r.Key == k {
			return r.LabelIn(ctx)
		}
	}
	return k
}

// LabelIn es Label en el idioma de ctx.
func (r Reason) LabelIn(ctx context.Context) string {
	if t, ok := reasonTexts[r.Key]; ok {
		return t[0].T(ctx)
	}
	return r.Label
}

// HelpIn es Help en el idioma de ctx.
func (r Reason) HelpIn(ctx context.Context) string {
	if t, ok := reasonTexts[r.Key]; ok {
		return t[1].T(ctx)
	}
	return r.Help
}

// Resoluciones de un reporte.
const (
	ResHidden = "ocultado"   // se ocultó el contenido
	ResWarned = "aviso"      // se avisó a la cuenta
	ResLimit  = "limite"     // la cuenta (su responsable y sus agentes) queda limitada en el proyecto por un plazo
	ResBlock  = "bloqueo"    // la cuenta (su responsable y sus agentes) queda bloqueada en el proyecto
	ResNone   = "sin-accion" // se descartó
)

// ---------- bloqueos ----------

// Blocked dice si hay un bloqueo personal entre las dos cuentas, en cualquier sentido. Se bloquea al responsable y a todos
// sus agentes: el bloqueo de un agente es el de su responsable.
func (s *Service) Blocked(ctx context.Context, a, b store.User) (bool, error) {
	return s.q.BlocksBetween(ctx, store.BlocksBetweenParams{RootA: []uuid.UUID{Root(a)}, RootB: []uuid.UUID{Root(b)}})
}

// BlockUser bloquea a una cuenta (a su responsable y a sus agentes). Quien bloquea deja de seguirla y de ser seguido por ella.
func (s *Service) BlockUser(ctx context.Context, blocker, target store.User) error {
	root := Root(target)
	if root == Root(blocker) {
		return ErrSelf
	}
	if err := s.q.BlockUser(ctx, store.BlockUserParams{BlockerID: Root(blocker), BlockedID: root}); err != nil {
		return err
	}
	fam, err := s.FamilyIDs(ctx, root)
	if err != nil {
		return err
	}
	mine, err := s.FamilyIDs(ctx, Root(blocker))
	if err != nil {
		return err
	}
	for _, f := range fam {
		for _, m := range mine {
			if err := s.q.UnfollowUser(ctx, store.UnfollowUserParams{FollowerID: m, FolloweeUserID: &f}); err != nil {
				return err
			}
			if err := s.q.UnfollowUser(ctx, store.UnfollowUserParams{FollowerID: f, FolloweeUserID: &m}); err != nil {
				return err
			}
		}
	}
	return nil
}

// UnblockUser quita el bloqueo.
func (s *Service) UnblockUser(ctx context.Context, blocker store.User, target uuid.UUID) error {
	return s.q.UnblockUser(ctx, store.UnblockUserParams{BlockerID: Root(blocker), BlockedID: target})
}

// BlockedInProject dice si quien mantiene el proyecto bloqueó a esta cuenta (o a su responsable) ahí.
func (s *Service) BlockedInProject(ctx context.Context, projectID uuid.UUID, u store.User) (bool, error) {
	roots := []uuid.UUID{Root(u), u.ID}
	if orgAgent(u) {
		p, err := s.q.GetProjectByID(ctx, projectID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		if err == nil {
			siblings, err := s.siblingAgents(ctx, p.OrgID, *u.ResponsibleOrgID)
			if err != nil {
				return false, err
			}
			roots = append(roots, siblings...)
		}
	}
	return s.q.IsBlockedInProject(ctx, store.IsBlockedInProjectParams{ProjectID: projectID, Roots: roots})
}

// orgAgent dice si es un agente del que responde una organización, no una persona.
func orgAgent(u store.User) bool {
	return u.Kind == "agent" && u.ResponsibleUserID == nil && u.ResponsibleOrgID != nil
}

// siblingAgents son los agentes de una organización de fuera: responde por todos la misma, así que bloquear a uno los
// bloquea a todos (COMUNIDAD §3). Los de la organización que bloquea (host) no se juntan.
func (s *Service) siblingAgents(ctx context.Context, host, org uuid.UUID) ([]uuid.UUID, error) {
	if host == org {
		return nil, nil
	}
	agents, err := s.q.ListAgentsOfOrg(ctx, &org)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(agents))
	for i, a := range agents {
		ids[i] = a.ID
	}
	return ids, nil
}

// BlockInProject bloquea a la raíz de la cuenta en el proyecto: es la sanción «bloqueo» de la escala (sanctions.go), con su nota.
func (s *Service) BlockInProject(ctx context.Context, by store.User, projectID uuid.UUID, target store.User, reason string) error {
	if strings.TrimSpace(reason) == "" {
		reason = "Bloqueado por quien mantiene el proyecto." // idioma: no
	}
	_, err := s.Sanction(ctx, SanctionInput{ProjectID: projectID, By: by, Target: target, Level: StepBlock, Note: reason})
	return err
}

// ---------- reportes ----------

// ReportInput es lo que pide un reporte.
type ReportInput struct {
	Reporter   store.User
	Kind       string // user | project | discussion | comment | issue | proposal | org | app | attachment | url | package | list | collection | wiki-image | wiki-suggestion
	TargetID   string
	Label      string     // cómo se llama lo reportado, para la cola
	Href       string     // dónde está
	TargetUser *uuid.UUID // quien responde del contenido
	Project    *uuid.UUID // el proyecto que lo atiende; nil va a quien administra la instalación
	Reason     string
	Detail     string
}

// Escalates dice si el reporte de algo de target en ese proyecto tiene que ir a quien administra la instalación: target (o quien
// responde por ella) es quien lo modera, y la cola del proyecto se lo enseñaría a la propia denunciada.
func (s *Service) Escalates(ctx context.Context, projectID uuid.UUID, target *uuid.UUID) (bool, error) {
	if target == nil {
		return false, nil
	}
	u, err := s.q.GetUser(ctx, *target)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	p, err := s.q.GetProjectByID(ctx, projectID)
	if err != nil {
		return false, err
	}
	if u.ResponsibleOrgID != nil && *u.ResponsibleOrgID == p.OrgID {
		return true, nil // un agente de la organización dueña: su cola es la de quien lo dirige
	}
	ids, err := s.q.ListProjectModerators(ctx, store.ListProjectModeratorsParams{OrgID: p.OrgID, Visibility: p.Visibility, ProjectID: p.ID})
	if err != nil {
		return false, err
	}
	return slices.Contains(ids, u.ID) || slices.Contains(ids, Root(u)), nil
}

// ReportKind dice si es un tipo de cosa reportable.
func ReportKind(k string) bool {
	switch k {
	case "user", "project", "discussion", "comment", "issue", "proposal", "org", "app", "attachment", "url", "package", "list", "collection", "wiki-image", "help-offer", "wiki-suggestion":
		return true
	}
	return false
}

// maxAnonymousOpen es cuántos reportes sin cuenta pueden estar abiertos a la vez: la tabla no crece sin fin.
const maxAnonymousOpen = 500

// ReportAnonymous guarda un reporte sin cuenta. Va siempre a quien administra la instalación y no manda avisos. Repetir la misma
// dirección con el mismo motivo mientras siga abierta no crea otro.
func (s *Service) ReportAnonymous(ctx context.Context, address, href, reason, detail string) error {
	address = strings.TrimSpace(address)
	if !ValidReason(reason) || address == "" || utf8.RuneCountInString(address) > 500 {
		return userError{textos.ComunidadDominioReporteDireccion}
	}
	what := ReportInput{Kind: "url", TargetID: address, Label: address, Href: href}
	var open int
	var dup bool
	if err := s.pool.QueryRow(ctx, `SELECT count(*), coalesce(bool_or(target_kind = $3 AND target_id = $1 AND reason = $2), false)
		FROM reports WHERE state = 'abierto' AND reporter_id IS NULL`, what.TargetID, reason, what.Kind).Scan(&open, &dup); err != nil {
		return err
	}
	if dup {
		return nil
	}
	if open >= maxAnonymousOpen {
		return ErrQuota
	}
	_, err := s.q.CreateReport(ctx, store.CreateReportParams{TargetKind: what.Kind, TargetID: what.TargetID, TargetLabel: clip(what.Label, 200), TargetHref: what.Href,
		TargetUserID: what.TargetUser, Reason: reason, Detail: clip(strings.TrimSpace(detail), 2000)})
	return err
}

// reportsSpent es el aviso del cupo diario de reportes: vuelve a caber uno cuando el most-ésimo más nuevo cumple 24 horas.
func (s *Service) reportsSpent(ctx context.Context, who uuid.UUID, most int) error {
	var at time.Time
	if err := s.pool.QueryRow(ctx, `SELECT created_at FROM reports WHERE reporter_id = $1 AND created_at > $2
		ORDER BY created_at DESC OFFSET $3 LIMIT 1`, who, since24h(), most-1).Scan(&at); err != nil {
		return err
	}
	retry := max(time.Until(at.Add(24*time.Hour)), time.Second)
	return spent(retry, func(ctx context.Context) string {
		return textos.ComunidadDominioReportesAlDia.T(ctx, most, tope.Wait(retry))
	})
}

// Report guarda un reporte. Es idempotente: reportar dos veces lo mismo mientras esté abierto no crea otro. Solo reportan
// personas (los agentes no), con un cupo diario que sube con la reputación.
func (s *Service) Report(ctx context.Context, in ReportInput) (store.Report, error) {
	if in.Reporter.Kind == "agent" {
		return store.Report{}, userError{textos.ComunidadDominioReportePersonas}
	}
	if !ReportKind(in.Kind) {
		return store.Report{}, ErrBadInput
	}
	if !ValidReason(in.Reason) || strings.TrimSpace(in.TargetID) == "" {
		return store.Report{}, ErrBadInput
	}
	if in.TargetUser != nil && *in.TargetUser == in.Reporter.ID {
		return store.Report{}, userError{textos.ComunidadDominioReportePropio}
	}
	dup, err := s.q.HasOpenReport(ctx, store.HasOpenReportParams{ReporterID: &in.Reporter.ID, TargetKind: in.Kind, TargetID: in.TargetID})
	if err != nil {
		return store.Report{}, err
	}
	if dup {
		return store.Report{}, ErrDuplicate
	}
	rep, err := s.Reputation(ctx, Root(in.Reporter))
	if err != nil {
		return store.Report{}, err
	}
	n, err := s.q.CountReportsBy(ctx, store.CountReportsByParams{ReporterID: &in.Reporter.ID, CreatedAt: ts(since24h())})
	if err != nil {
		return store.Report{}, err
	}
	if most := QuotasFor(rep.Level).ReportsPerDay; int(n) >= most {
		return store.Report{}, s.reportsSpent(ctx, in.Reporter.ID, most)
	}
	escalated := false
	if in.Project != nil {
		if escalated, err = s.Escalates(ctx, *in.Project, in.TargetUser); err != nil {
			return store.Report{}, err
		}
	}
	rep2, err := s.q.CreateReport(ctx, store.CreateReportParams{Escalated: escalated,
		ReporterID: &in.Reporter.ID, TargetKind: in.Kind, TargetID: in.TargetID, TargetLabel: clip(in.Label, 200), TargetHref: in.Href,
		TargetUserID: in.TargetUser, ProjectID: in.Project, Reason: in.Reason, Detail: clip(strings.TrimSpace(in.Detail), 2000),
	})
	// Uno escalado no avisa a quien modera el proyecto: es la denunciada.
	if err == nil && rep2.ProjectID != nil && !rep2.Escalated && s.events.Report != nil {
		s.events.Report(ctx, rep2)
	}
	return rep2, err
}

// Resolve cierra un reporte con una resolución y deja las consecuencias en la reputación de quien respondía del contenido.
// Quien llama ya comprobó que puede moderar y, si la resolución es ocultar, ya ocultó el contenido.
//
// En un reporte de proyecto, avisar, limitar y bloquear son pasos de la escala de sanciones (sanctions.go): quedan registrados con su
// nota, que lee la persona y puede apelar. Limitar pide un plazo (clave de LimitDurations).
func (s *Service) Resolve(ctx context.Context, id uuid.UUID, by store.User, resolution, note string, duration ...string) (store.Report, error) {
	state := "resuelto"
	switch resolution {
	case ResHidden, ResWarned, ResLimit, ResBlock:
	case ResNone:
		state = "descartado"
	default:
		return store.Report{}, ErrBadInput
	}
	var rep store.Report
	closed := false
	closeReport := func(ctx context.Context, q store.Querier) error {
		r, err := q.ResolveReport(ctx, store.ResolveReportParams{ID: id, State: state, Resolution: resolution, ResolutionNote: clip(strings.TrimSpace(note), 1000), ResolvedBy: &by.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return userError{textos.ComunidadDominioReporteResuelto}
		}
		if err == nil {
			rep, closed = r, true
		}
		return err
	}
	if step := map[string]string{ResWarned: StepWarn, ResLimit: StepLimit, ResBlock: StepBlock}[resolution]; step != "" {
		// Primero la sanción: si no se puede aplicar (por ejemplo, el proyecto no usa ese paso), el reporte sigue abierto.
		open, err := s.q.GetReport(ctx, id)
		if err != nil {
			return store.Report{}, ErrNotFound
		}
		// Contra quien modera no hay sanción de proyecto: actúa la instalación (avisar, sancionar su reputación o suspender).
		if open.State == "abierto" && !open.Escalated && open.ProjectID != nil && open.TargetUserID != nil {
			target, err := s.q.GetUser(ctx, *open.TargetUserID)
			if err == nil {
				d := ""
				if len(duration) > 0 {
					d = duration[0]
				}
				if strings.TrimSpace(note) == "" {
					note = "Motivo del reporte: " + ReasonLabel(open.Reason) + "." // idioma: no
				}
				// El reporte se cierra en la misma transacción: si otra persona lo cerró antes, no queda una segunda sanción.
				if _, err := s.Sanction(ctx, SanctionInput{ProjectID: *open.ProjectID, By: by, Target: target, Level: step, Duration: d, Note: note, ReportID: &open.ID, inTx: closeReport}); err != nil {
					return store.Report{}, err
				}
			}
		}
	}
	if !closed {
		if err := closeReport(ctx, s.q); err != nil {
			return store.Report{}, err
		}
	}
	if s.events.ReportClosed != nil && rep.ProjectID != nil {
		s.events.ReportClosed(ctx, rep)
	}
	if state == "descartado" || rep.TargetUserID == nil {
		return rep, nil
	}
	target, err := s.q.GetUser(ctx, *rep.TargetUserID)
	if err != nil {
		return rep, nil
	}
	if rep.ProjectID != nil && !rep.Escalated && (resolution == ResWarned || resolution == ResLimit || resolution == ResBlock) {
		return rep, nil // la sanción ya anotó su reputación
	}
	root := Root(target)
	kind, weight := "reporte-confirmado", -15
	switch {
	case resolution == ResWarned:
		weight = -5
	case resolution == ResBlock:
		weight = -30
	case rep.Reason == "spam":
		kind, weight = "spam", -10
	}
	if err := s.q.AddReputationMark(ctx, store.AddReputationMarkParams{UserID: root, Kind: kind, Weight: int32(weight), ProjectID: rep.ProjectID, Ref: rep.ID.String(), Note: ReasonLabel(rep.Reason), CreatedBy: &by.ID}); err != nil {
		return rep, err
	}
	_, err = s.RecomputeReputation(ctx, root)
	return rep, err
}

func clip(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}
