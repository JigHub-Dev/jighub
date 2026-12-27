package community

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Events son los avisos de moderación: la capa web los convierte en notificaciones (internal/notify). Todos son opcionales.
type Events struct {
	Report         func(ctx context.Context, r store.Report)                    // llegó un reporte a la cola de un proyecto
	ReportClosed   func(ctx context.Context, r store.Report)                    // se resolvió: el aviso a quien modera ya no hace falta
	Sanction       func(ctx context.Context, sn store.Sanction)                 // se sancionó a alguien: lo lee la persona
	Appeal         func(ctx context.Context, a store.Appeal, sn store.Sanction) // llegó una apelación a quien la revisa
	AppealResolved func(ctx context.Context, a store.Appeal, sn store.Sanction) // se resolvió: lo lee la persona y se cierra el aviso a quien revisa
}

// SetEvents conecta los avisos de moderación.
func (s *Service) SetEvents(e Events) { s.events = e }

// Código de conducta con sanciones y apelación (COMUNIDAD §6.10). Cada proyecto declara qué pasos de la escala usa. Quien lo mantiene
// los aplica desde la cola de reportes o a mano; la sanción recae en la persona responsable (y con ella en todos sus agentes). La persona
// lee la nota que se le dejó y puede apelar una vez por sanción; la apelación la resuelve otra persona, con motivo.
const (
	StepWarn  = "aviso"
	StepLimit = "limite"
	StepBlock = "bloqueo"
)

// Step es un paso de la escala de sanciones.
type Step struct{ Key, Label, Help string }

// stepTexts son el nombre y la ayuda de cada paso.
var stepTexts = map[string][2]idioma.Texto{
	StepWarn:  {textos.ComunidadDominioPasoAviso, textos.ComunidadDominioPasoAvisoAyuda},
	StepLimit: {textos.ComunidadDominioPasoLimite, textos.ComunidadDominioPasoLimiteAyuda},
	StepBlock: {textos.ComunidadDominioPasoBloqueo, textos.ComunidadDominioPasoBloqueoAyuda},
}

func step(key string) Step {
	t := stepTexts[key]
	return Step{key, t[0].En(idioma.ES), t[1].En(idioma.ES)}
}

// Steps es la escala, de menor a mayor.
var Steps = []Step{step(StepWarn), step(StepLimit), step(StepBlock)}

// LabelIn es Label en el idioma de ctx.
func (s Step) LabelIn(ctx context.Context) string {
	if t, ok := stepTexts[s.Key]; ok {
		return t[0].T(ctx)
	}
	return s.Label
}

// HelpIn es Help en el idioma de ctx.
func (s Step) HelpIn(ctx context.Context) string {
	if t, ok := stepTexts[s.Key]; ok {
		return t[1].T(ctx)
	}
	return s.Help
}

// StepLabel es el nombre de un paso.
func StepLabel(k string) string { return StepLabelIn(enEspanol, k) }

// StepLabelIn es StepLabel en el idioma de ctx.
func StepLabelIn(ctx context.Context, k string) string {
	for _, s := range Steps {
		if s.Key == k {
			return s.LabelIn(ctx)
		}
	}
	return k
}

func validStep(k string) bool {
	for _, s := range Steps {
		if s.Key == k {
			return true
		}
	}
	return false
}

// weights de reputación por paso: lo mismo que ya costaba un reporte confirmado, un aviso y un bloqueo.
func stepWeight(k string) int {
	switch k {
	case StepWarn:
		return -5
	case StepLimit:
		return -15
	}
	return -30
}

// Conduct es lo que un proyecto declara de su código de conducta.
type Conduct struct {
	Steps      []string // los pasos que usa, en el orden de la escala
	Note       string   // cómo lo aplica; lo lee quien sea sancionado
	Customized bool
}

// DefaultConduct es el de un proyecto que nadie ajustó: los tres pasos.
func DefaultConduct() Conduct { return Conduct{Steps: []string{StepWarn, StepLimit, StepBlock}} }

// Has dice si el proyecto usa ese paso.
func (c Conduct) Has(step string) bool {
	for _, s := range c.Steps {
		if s == step {
			return true
		}
	}
	return false
}

// ConductOf lee la declaración de un proyecto.
func (s *Service) ConductOf(ctx context.Context, projectID uuid.UUID) (Conduct, error) {
	r, err := s.q.GetProjectConduct(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultConduct(), nil
	}
	if err != nil {
		return Conduct{}, err
	}
	return Conduct{Steps: orderSteps(r.Steps), Note: r.Note, Customized: true}, nil
}

func orderSteps(in []string) []string {
	var out []string
	for _, st := range Steps {
		for _, k := range in {
			if k == st.Key {
				out = append(out, k)
				break
			}
		}
	}
	return out
}

// SetConduct guarda los pasos que usa el proyecto y su nota. Hace falta al menos uno.
func (s *Service) SetConduct(ctx context.Context, p store.Project, by store.User, steps []string, note string) (Conduct, error) {
	if by.Kind == "agent" {
		return Conduct{}, userError{textos.ComunidadDominioConductaPersonas}
	}
	for _, k := range steps {
		if !validStep(k) {
			return Conduct{}, ErrBadInput
		}
	}
	steps = orderSteps(steps)
	if len(steps) == 0 {
		return Conduct{}, userError{textos.ComunidadDominioConductaUnPaso}
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 1000 {
		return Conduct{}, userError{textos.ComunidadDominioConductaNota}
	}
	r, err := s.q.SetProjectConduct(ctx, store.SetProjectConductParams{ProjectID: p.ID, Steps: steps, Note: note, UpdatedBy: &by.ID})
	if err != nil {
		return Conduct{}, err
	}
	return Conduct{Steps: orderSteps(r.Steps), Note: r.Note, Customized: true}, nil
}

// SanctionInput es lo que pide una sanción.
type SanctionInput struct {
	ProjectID uuid.UUID
	By        store.User
	Target    store.User
	Level     string
	Duration  string // clave de LimitDurations; solo para el límite
	Note      string // lo que lee la persona sancionada
	ReportID  *uuid.UUID
	// inTx corre al final de la transacción que la guarda; si falla, no se guarda nada (Resolve cierra así su reporte).
	inTx func(ctx context.Context, q store.Querier) error
}

// Sanction aplica un paso de la escala a la persona responsable de la cuenta: lo registra, lo hace efectivo (el límite y el bloqueo
// cortan la participación) y lo anota en su reputación. Quien llama ya comprobó que modera el proyecto.
func (s *Service) Sanction(ctx context.Context, in SanctionInput) (store.Sanction, error) {
	if in.By.Kind == "agent" {
		return store.Sanction{}, userError{textos.ComunidadDominioSancionesPersonas}
	}
	if !validStep(in.Level) {
		return store.Sanction{}, ErrBadInput
	}
	cond, err := s.ConductOf(ctx, in.ProjectID)
	if err != nil {
		return store.Sanction{}, err
	}
	if !cond.Has(in.Level) {
		return store.Sanction{}, userData(func(ctx context.Context) string {
			return textos.ComunidadDominioPasoNoUsado.T(ctx, strings.ToLower(StepLabelIn(ctx, in.Level)))
		})
	}
	root := Root(in.Target)
	if root == Root(in.By) {
		return store.Sanction{}, ErrSelf
	}
	rootUser, err := s.q.GetUser(ctx, root)
	if err != nil {
		return store.Sanction{}, err
	}
	p, err := s.q.GetProjectByID(ctx, in.ProjectID)
	if err != nil {
		return store.Sanction{}, err
	}
	if _, maintainer := s.accessOf(ctx, rootUser, p); maintainer {
		return store.Sanction{}, userError{textos.ComunidadDominioSancionMantenedor}
	}
	note := clip(strings.TrimSpace(in.Note), 1000)
	if note == "" {
		return store.Sanction{}, userError{textos.ComunidadDominioSancionNota}
	}
	var expires *time.Time
	if in.Level == StepLimit {
		var d time.Duration
		for _, x := range LimitDurations {
			if x.Key == in.Duration {
				d = x.D
			}
		}
		if d == 0 {
			return store.Sanction{}, userError{textos.ComunidadDominioSancionPlazo}
		}
		t := time.Now().Add(d)
		expires = &t
	}
	w := stepWeight(in.Level)
	var out store.Sanction
	var repeated bool
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		// Doble envío del formulario: una sanción igual recién puesta es la misma, sin restar reputación ni avisar otra vez.
		if err := q.LockReportTarget(ctx, "sancion:"+in.ProjectID.String()+":"+root.String()); err != nil {
			return err
		}
		prev, err := q.ListSanctionsOfUser(ctx, store.ListSanctionsOfUserParams{ProjectID: in.ProjectID, Roots: []uuid.UUID{root}})
		if err != nil {
			return err
		}
		for _, p := range prev {
			if !p.LiftedAt.Valid && p.Level == in.Level && p.Note == note && p.CreatedBy != nil && *p.CreatedBy == in.By.ID &&
				(p.ReportID == nil) == (in.ReportID == nil) && (p.ReportID == nil || *p.ReportID == *in.ReportID) &&
				time.Since(p.CreatedAt.Time) < time.Minute && (expires == nil || (p.ExpiresAt.Valid && expires.Sub(p.ExpiresAt.Time).Abs() < time.Minute)) {
				repeated = true
				out, err = q.GetSanction(ctx, p.ID)
				return err
			}
		}
		var exp = pgNullTime(expires)
		out, err = q.InsertSanction(ctx, store.InsertSanctionParams{ProjectID: in.ProjectID, UserID: root, Level: in.Level, Note: note, ReportID: in.ReportID, Weight: int32(w), ExpiresAt: exp, CreatedBy: &in.By.ID})
		if err != nil {
			return err
		}
		if in.Level != StepWarn {
			if err := q.SanctionBlock(ctx, store.SanctionBlockParams{ProjectID: in.ProjectID, UserID: root, Reason: clip(note, 300), CreatedBy: &in.By.ID, ExpiresAt: exp, SanctionID: &out.ID}); err != nil {
				return err
			}
		}
		if err := q.AddReputationMark(ctx, store.AddReputationMarkParams{UserID: root, Kind: "reporte-confirmado", Weight: int32(w), ProjectID: &in.ProjectID, Ref: out.ID.String(), Note: "Sanción: " + strings.ToLower(StepLabel(in.Level)), CreatedBy: &in.By.ID}); err != nil { // idioma: no
			return err
		}
		if in.inTx != nil {
			return in.inTx(ctx, q)
		}
		return nil
	})
	if err != nil || repeated {
		return out, err
	}
	if _, err = s.RecomputeReputation(ctx, root); err != nil {
		return out, err
	}
	if s.events.Sanction != nil {
		s.events.Sanction(ctx, out)
	}
	return out, nil
}

// LiftSanction quita una sanción vigente: libera el bloqueo que puso y, si giveBack, devuelve los puntos de reputación que costó.
func (s *Service) LiftSanction(ctx context.Context, id uuid.UUID, by store.User, reason string, giveBack bool) (store.Sanction, error) {
	var out store.Sanction
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		var err error
		out, err = liftSanction(ctx, q, id, by, reason, giveBack)
		return err
	})
	if err != nil {
		return out, err
	}
	_, err = s.RecomputeReputation(ctx, out.UserID)
	return out, err
}

// liftSanction es LiftSanction dentro de una transacción ya abierta, sin recalcular la reputación.
func liftSanction(ctx context.Context, q *store.Queries, id uuid.UUID, by store.User, reason string, giveBack bool) (store.Sanction, error) {
	out, err := q.LiftSanction(ctx, store.LiftSanctionParams{ID: id, LiftedBy: &by.ID, LiftReason: clip(strings.TrimSpace(reason), 1000)})
	if errors.Is(err, pgx.ErrNoRows) {
		return out, userError{textos.ComunidadDominioSancionNoVigente}
	}
	if err != nil {
		return out, err
	}
	if err := q.UnblockSanction(ctx, store.UnblockSanctionParams{ProjectID: out.ProjectID, UserID: out.UserID, SanctionID: &id}); err != nil {
		return out, err
	}
	// Si la persona sigue con otra sanción que corta (el bloqueo es uno por persona), esa vuelve a mandar.
	if rest, err := q.StrongestBlockingSanction(ctx, store.StrongestBlockingSanctionParams{ProjectID: out.ProjectID, UserID: out.UserID}); err == nil {
		if err := q.SanctionBlock(ctx, store.SanctionBlockParams{ProjectID: rest.ProjectID, UserID: rest.UserID, Reason: clip(rest.Note, 300), CreatedBy: rest.CreatedBy, ExpiresAt: rest.ExpiresAt, SanctionID: &rest.ID}); err != nil {
			return out, err
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	if giveBack && out.Weight < 0 {
		return out, q.AddReputationMark(ctx, store.AddReputationMarkParams{UserID: out.UserID, Kind: "ajuste", Weight: -out.Weight, ProjectID: &out.ProjectID, Ref: id.String(), Note: "Sanción levantada tras una apelación", CreatedBy: &by.ID}) // idioma: no
	}
	return out, nil
}

// SanctionRow es una sanción con lo que hace falta para pintarla.
type SanctionRow struct {
	ID         uuid.UUID
	Level      string
	Note       string
	By         string
	At         time.Time
	Expires    *time.Time
	Lifted     bool
	LiftReason string
	Active     bool // sigue pesando: no se levantó ni venció
	Appeal     *AppealRow
	Target     string // @handle (en la cola del proyecto)
	TargetName string
}

// AppealRow es una apelación.
type AppealRow struct {
	ID         uuid.UUID
	State      string // abierta | aceptada | rechazada
	Body       string
	Note       string
	ResolvedBy string
	ResolvedAt *time.Time
	At         time.Time
}

func pgNullTime(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return ts(*t)
}

// SanctionsOf son las sanciones de una persona (con las de sus agentes, que comparten responsable) en un proyecto, la más nueva primero.
func (s *Service) SanctionsOf(ctx context.Context, projectID uuid.UUID, u store.User) ([]SanctionRow, error) {
	rows, err := s.q.ListSanctionsOfUser(ctx, store.ListSanctionsOfUserParams{ProjectID: projectID, Roots: []uuid.UUID{Root(u)}})
	if err != nil {
		return nil, err
	}
	out := make([]SanctionRow, 0, len(rows))
	now := time.Now()
	for _, r := range rows {
		row := SanctionRow{ID: r.ID, Level: r.Level, Note: r.Note, By: r.ByHandle, At: r.CreatedAt.Time, Lifted: r.LiftedAt.Valid, LiftReason: r.LiftReason}
		if r.ExpiresAt.Valid {
			t := r.ExpiresAt.Time
			row.Expires = &t
		}
		row.Active = !row.Lifted && (row.Expires == nil || row.Expires.After(now)) && r.Level != StepWarn
		if r.AppealID != nil {
			ap := &AppealRow{ID: *r.AppealID, Body: deref(r.AppealBody), Note: deref(r.AppealNote), State: deref(r.AppealState), ResolvedBy: r.AppealByHandle}
			if r.AppealResolvedAt.Valid {
				t := r.AppealResolvedAt.Time
				ap.ResolvedAt = &t
			}
			row.Appeal = ap
		}
		out = append(out, row)
	}
	return out, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// SanctionsOfProject son las últimas sanciones del proyecto, para quien lo modera.
func (s *Service) SanctionsOfProject(ctx context.Context, projectID uuid.UUID, n int) ([]SanctionRow, error) {
	rows, err := s.q.ListSanctionsOfProject(ctx, store.ListSanctionsOfProjectParams{ProjectID: projectID, Limit: int32(n)})
	if err != nil {
		return nil, err
	}
	out := make([]SanctionRow, 0, len(rows))
	now := time.Now()
	for _, r := range rows {
		row := SanctionRow{ID: r.ID, Level: r.Level, Note: r.Note, By: r.ByHandle, At: r.CreatedAt.Time, Lifted: r.LiftedAt.Valid, LiftReason: r.LiftReason, Target: r.TargetHandle, TargetName: r.TargetName}
		if r.ExpiresAt.Valid {
			t := r.ExpiresAt.Time
			row.Expires = &t
		}
		row.Active = !row.Lifted && (row.Expires == nil || row.Expires.After(now)) && r.Level != StepWarn
		if r.AppealID != nil {
			row.Appeal = &AppealRow{ID: *r.AppealID, State: deref(r.AppealState)}
		}
		out = append(out, row)
	}
	return out, nil
}

// UnblockInProject quita el bloqueo o el límite de una persona en el proyecto: levanta sus sanciones vigentes. No devuelve reputación
// (eso solo lo hace una apelación aceptada). changed dice si había algo que levantar.
func (s *Service) UnblockInProject(ctx context.Context, by store.User, projectID, userID uuid.UUID, reason string) (changed bool, err error) {
	ids, err := s.q.ActiveSanctionIDsOfUser(ctx, store.ActiveSanctionIDsOfUserParams{ProjectID: projectID, UserID: userID})
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		_, err := s.LiftSanction(ctx, id, by, reason, false)
		if err != nil && !IsUser(err) {
			return changed, err
		}
		changed = changed || err == nil
	}
	n, err := s.q.UnblockProjectUser(ctx, store.UnblockProjectUserParams{ProjectID: projectID, UserID: userID}) // bloqueos antiguos sin sanción
	return changed || n > 0, err
}

// ---------- apelaciones ----------

// Appeal abre la apelación de una sanción. Solo la apela la persona sancionada (los agentes no: lo hace su responsable) y solo una vez.
func (s *Service) Appeal(ctx context.Context, sanctionID uuid.UUID, by store.User, body string) (store.Appeal, error) {
	if by.Kind == "agent" {
		return store.Appeal{}, userError{textos.ComunidadDominioApelaResponsable}
	}
	sn, err := s.q.GetSanction(ctx, sanctionID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && sn.UserID != by.ID) {
		return store.Appeal{}, ErrNotFound
	}
	if err != nil {
		return store.Appeal{}, err
	}
	if sn.LiftedAt.Valid {
		return store.Appeal{}, userError{textos.ComunidadDominioSancionLevantada}
	}
	body = strings.TrimSpace(body)
	if n := len([]rune(body)); n == 0 || n > 2000 {
		return store.Appeal{}, userError{textos.ComunidadDominioSancionVersion}
	}
	ap, err := s.q.InsertAppeal(ctx, store.InsertAppealParams{SanctionID: sanctionID, ProjectID: sn.ProjectID, UserID: by.ID, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "appeals_sanction_key") {
			return store.Appeal{}, userError{textos.ComunidadDominioSancionConApelacion}
		}
		return store.Appeal{}, err
	}
	if s.events.Appeal != nil {
		s.events.Appeal(ctx, ap, sn)
	}
	return ap, nil
}

// AppealReviewers son las personas que pueden resolver una apelación: quienes moderan el proyecto o administran la instalación, menos
// quien puso la sanción. Si no queda nadie más, la resuelve quien la puso: así una instalación de una sola persona no se atasca.
func (s *Service) AppealReviewers(ctx context.Context, p store.Project, sn store.Sanction) (ids []uuid.UUID, soloSanctioner bool, err error) {
	mods, err := s.q.ListProjectModerators(ctx, store.ListProjectModeratorsParams{OrgID: p.OrgID, Visibility: p.Visibility, ProjectID: p.ID})
	if err != nil {
		return nil, false, err
	}
	for _, m := range mods {
		if sn.CreatedBy != nil && m == *sn.CreatedBy {
			continue
		}
		ids = append(ids, m)
	}
	if len(ids) == 0 && sn.CreatedBy != nil {
		return []uuid.UUID{*sn.CreatedBy}, true, nil
	}
	return ids, false, nil
}

// ResolveAppeal acepta (levanta la sanción y devuelve los puntos) o rechaza una apelación abierta, con el motivo que lee la persona.
func (s *Service) ResolveAppeal(ctx context.Context, id uuid.UUID, by store.User, accept bool, note string) (store.Appeal, store.Sanction, error) {
	if by.Kind == "agent" {
		return store.Appeal{}, store.Sanction{}, userError{textos.ComunidadDominioApelacionResuelvePersonas}
	}
	ap, err := s.q.GetAppeal(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ap, store.Sanction{}, ErrNotFound
	}
	if err != nil {
		return ap, store.Sanction{}, err
	}
	note = strings.TrimSpace(note)
	if note == "" {
		return ap, store.Sanction{}, userError{textos.ComunidadDominioSancionExplica}
	}
	sn, err := s.q.GetSanction(ctx, ap.SanctionID)
	if err != nil {
		return ap, sn, err
	}
	p, err := s.q.GetProjectByID(ctx, ap.ProjectID)
	if err != nil {
		return ap, sn, err
	}
	reviewers, _, err := s.AppealReviewers(ctx, p, sn)
	if err != nil {
		return ap, sn, err
	}
	allowed := false
	for _, r := range reviewers {
		allowed = allowed || r == by.ID
	}
	if !allowed {
		return ap, sn, userError{textos.ComunidadDominioSancionOtraPersona}
	}
	state := "rechazada"
	if accept {
		state = "aceptada"
	}
	// La decisión y el levantamiento van juntos: si algo falla, la apelación sigue abierta y se puede reintentar.
	var lifted store.Sanction
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		var err error
		ap, err = q.ResolveAppeal(ctx, store.ResolveAppealParams{ID: id, State: state, ResolutionNote: clip(note, 1000), ResolvedBy: &by.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return userError{textos.ComunidadDominioApelacionYaResuelta}
		}
		if err != nil || !accept {
			return err
		}
		out, err := liftSanction(ctx, q, sn.ID, by, "Apelación aceptada: "+note, true) // idioma: no
		if IsUser(err) {                                                               // ya no estaba vigente: la apelación queda decidida igual
			return nil
		}
		lifted = out
		return err
	})
	if err != nil {
		return ap, sn, err
	}
	if lifted.ID != uuid.Nil {
		sn = lifted
		if _, err := s.RecomputeReputation(ctx, sn.UserID); err != nil {
			slog.WarnContext(ctx, "apelación: no se pudo recalcular la reputación", "sanción", sn.ID, "error", err)
		}
	}
	if s.events.AppealResolved != nil {
		s.events.AppealResolved(ctx, ap, sn)
	}
	return ap, sn, nil
}
