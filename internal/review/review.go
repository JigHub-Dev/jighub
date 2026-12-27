// Package review es la revisión posterior de un land, con el modelo de jig: se revisa después de unir y nunca bloquea el
// tronco. Un land puede marcarse «revisado» o «con reparos»; los reparos quedan abiertos hasta que alguien los resuelve.
//
// La revisión vive en la base de jighub (quién, cuándo y por qué). En la ficha del @N queda además una nota (`review-ok` o
// `review-concern`) firmada por quien revisa, con el resultado y un enlace: a jig no va texto que una persona pueda borrar en
// jighub. Resolver el reparo cierra también la nota. La nota es de mejor esfuerzo: si jig no la acepta, la revisión queda «solo en
// jighub».
package review

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/autoria"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// States son los estados de una revisión.
var States = []string{"ok", "concern"}

// Errores.
var (
	ErrState    = idioma.NuevoError(textos.ProyectoBaseBRevisionEstado)
	ErrNeedBody = idioma.NuevoError(textos.ProyectoBaseBExplicaReparo)
	ErrNoLand   = idioma.NuevoError(textos.ProyectoBaseBSinCambio)
	ErrNotOpen  = idioma.NuevoError(textos.ProyectoBaseBReparoCerrado)
	// ErrNothingToWithdraw: WithdrawOK sin un visto bueno propio vigente.
	ErrNothingToWithdraw = idioma.NuevoError(textos.ProyectoBaseBNadaQueRetirar)
	// ErrNotYourConcern: lo que actúa como agente intentó cerrar un reparo que no puso él (Resolve).
	ErrNotYourConcern = idioma.NuevoError(textos.ProyectoBaseBReparoAjeno)
)

// JigNotes es la puerta de salida hacia jig (*jigd.Client): deja y cierra notas a nombre de la cuenta `by`. jig no deja editar ni
// borrar una nota.
type JigNotes interface {
	Note(ctx context.Context, jigdProject string, tx uint64, kind, text, by string) (id string, err error)
	ResolveNote(ctx context.Context, jigdProject, id, by string) error
}

// jigWait es lo más que una revisión espera a jig: ya está guardada aquí.
const jigWait = 10 * time.Second

// jigContext sigue vivo aunque quien envió la petición se vaya: la revisión ya está guardada y su copia no debe quedar a medias.
func jigContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), jigWait)
}

// Service guarda las revisiones.
type Service struct {
	q    store.Querier
	conv *conv.Service
	// Jig, si no es nil, recibe una nota por cada revisión y el cierre de sus reparos (mejor esfuerzo).
	Jig JigNotes
	// BaseURL es el origen público de jighub: con él la nota enlaza la revisión.
	BaseURL string
}

// jigNote es lo que se escribe en jig de una revisión: el resultado y dónde leerla. jig corta a 300 caracteres lo que enseña de
// un reparo, así que no lleva nada más.
func (s *Service) jigNote(p conv.Project, tx uint64, id uuid.UUID, state, reviewerKind string) (kind, text string) {
	kind, text = "review-ok", "Visto bueno" // idioma: no: va a la historia de jig
	if reviewerKind == "agent" {            // en la historia del proyecto no se confunde con el de una persona
		text = "Visto bueno de un agente" // idioma: no: va a la historia de jig
	}
	if state == "concern" {
		kind, text = "review-concern", "Con reparos" // idioma: no: va a la historia de jig
	}
	return kind, text + ": " + strings.TrimRight(s.BaseURL, "/") + p.Base() + "/cambio/" + strconv.FormatUint(tx, 10) + "/revision#rev-" + id.String()
}

// New crea el servicio.
func New(q store.Querier, c *conv.Service) *Service { return &Service{q: q, conv: c} }

// Memo es el mismo servicio para una sola petición: las lecturas con las que se atribuye un cambio se hacen una vez aunque
// las pregunten OwnChange y Parties. Solo para leer: no se guarda ni se usa después de escribir.
func (s *Service) Memo() *Service {
	c := *s
	c.q = newMemoQ(s.q)
	return &c
}

func sub(p conv.Project, tx uint64) conv.Subject {
	return conv.Subject{Project: p, Kind: "land", Key: strconv.FormatUint(tx, 10)}
}

// responsiblePerson es la persona autora de @tx, o la que responde por el agente autor. nil si no hay prueba de quién es.
func (s *Service) responsiblePerson(ctx context.Context, project uuid.UUID, tx uint64) *uuid.UUID {
	c, err := autoria.DeCambio(ctx, s.q, project, tx)
	if err != nil || c.Autor == nil {
		return nil
	}
	u, err := s.q.GetUser(ctx, *c.Autor)
	if err != nil {
		return nil
	}
	if u.Kind == "agent" {
		return u.ResponsibleUserID
	}
	return &u.ID
}

// Add deja una revisión: state es "ok" (revisado) o "concern" (con reparos, el texto es obligatorio). Nadie da el visto bueno a
// lo suyo (ErrOwnChange, ver OwnChange); un reparo sí se puede dejar.
func (s *Service) Add(ctx context.Context, p conv.Project, jigdProject string, tx uint64, actor conv.Actor, state, body string) (store.LandReview, error) {
	body = strings.TrimSpace(body)
	if !slices.Contains(States, state) {
		return store.LandReview{}, ErrState
	}
	if state == "concern" && body == "" {
		return store.LandReview{}, ErrNeedBody
	}
	if len(body) > conv.MaxBody {
		return store.LandReview{}, conv.ErrTooLong
	}
	rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.LandReview{}, ErrNoLand
	} else if err != nil {
		return store.LandReview{}, err
	}
	if err := s.conv.Writable(ctx, sub(p, tx)); err != nil { // un cambio bloqueado solo lo revisa quien hace triaje
		return store.LandReview{}, err
	}
	party, err := s.OwnChange(ctx, p, tx, actor)
	if err != nil {
		return store.LandReview{}, err
	}
	if party && state == "ok" {
		return store.LandReview{}, ErrOwnChange
	}
	if err := s.conv.Charge(ctx, actor, p.ID, len(body)); err != nil {
		return store.LandReview{}, err
	}
	r, err := s.q.InsertReview(ctx, store.InsertReviewParams{
		ProjectID: p.ID, Tx: int64(tx), State: state, ReviewerKind: actor.Kind, ReviewerID: actor.UserID, ReviewerName: actor.Name, Body: body, ByParty: party,
	})
	if err != nil {
		return r, err
	}
	s.completeRequests(ctx, p, tx, r)
	kind := "reviewed"
	if state == "concern" {
		kind = "concern"
	}
	if err := s.conv.RecordEvent(ctx, sub(p, tx), actor, kind, map[string]any{"review": r.ID.String(), "body": md.Excerpt(body, 200)}); err != nil {
		return r, err
	}
	if state == "concern" {
		// El autor se entera: el agente que entró el cambio y, si se sabe de qué cuenta es (internal/autoria), la persona.
		_ = s.conv.Notify(ctx, sub(p, tx), nil, rec.Agent, "review", actor, body)
		if person := s.responsiblePerson(ctx, p.ID, tx); person != nil && (actor.UserID == nil || *actor.UserID != *person) {
			_ = s.conv.Notify(ctx, sub(p, tx), person, "", "review", actor, body)
		}
	}
	if state == "ok" {
		// Quien responde por el cambio también se entera de que lo revisaron bien.
		if person := s.responsiblePerson(ctx, p.ID, tx); person != nil && (actor.UserID == nil || *actor.UserID != *person) {
			_ = s.conv.Notify(ctx, sub(p, tx), person, "", "review_ok", actor, body)
		}
	}
	if s.Jig != nil {
		jk, text := s.jigNote(p, tx, r.ID, state, r.ReviewerKind)
		jctx, cancel := jigContext(ctx)
		defer cancel()
		if id, err := s.Jig.Note(jctx, jigdProject, tx, jk, text, actor.Name); err != nil {
			slog.Warn("no se pudo anotar la revisión en jig", "tx", tx, "error", err)
		} else if err := s.q.MarkReviewSynced(context.WithoutCancel(ctx), store.MarkReviewSyncedParams{ID: r.ID, JigNoteID: &id}); err != nil {
			slog.Warn("la revisión está en jig pero no se pudo anotar", "tx", tx, "nota", id, "error", err)
		}
	}
	return r, nil
}

// Resolve cierra un reparo abierto, con una nota opcional de cómo se resolvió. Un agente solo el que puso él (ErrNotYourConcern),
// tenga o no permiso de entrar cambios y aunque responda por él alguien con más: cerrar el de otro sería quitarse de en medio la
// revisión. Es el único sitio que escribe resolved_at de un reparo: la regla vale para todas las rutas.
func (s *Service) Resolve(ctx context.Context, p conv.Project, jigdProject string, id uuid.UUID, actor conv.Actor, resolution string) error {
	r, err := s.q.GetReview(ctx, id)
	if err != nil || r.ProjectID != p.ID {
		return ErrNotOpen
	}
	if actor.Kind == "agent" && (actor.UserID == nil || r.ReviewerID == nil || *r.ReviewerID != *actor.UserID) {
		return ErrNotYourConcern
	}
	resolution = strings.TrimSpace(resolution)
	if len(resolution) > conv.MaxBody {
		return conv.ErrTooLong
	}
	if err := s.conv.Charge(ctx, actor, p.ID, len(resolution)); err != nil {
		return err
	}
	if _, err := s.q.ResolveReview(ctx, store.ResolveReviewParams{ID: id, ResolvedBy: &actor.Name, Resolution: resolution}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotOpen
		}
		return err
	}
	// El reparo ya está resuelto: el evento y el cierre en jig salen aunque quien lo pidió se haya ido.
	err = s.conv.RecordEvent(context.WithoutCancel(ctx), sub(p, uint64(r.Tx)), actor, "concern_resolved", map[string]any{"review": id.String()})
	if s.Jig != nil && r.JigNoteID != nil {
		jctx, cancel := jigContext(ctx)
		defer cancel()
		if err := s.Jig.ResolveNote(jctx, jigdProject, *r.JigNoteID, actor.Name); err != nil {
			slog.Warn("el reparo sigue abierto en jig", "tx", r.Tx, "nota", *r.JigNoteID, "error", err)
		}
	}
	return err
}

// WithdrawOK retira los vistos buenos de actor en @tx, dados por error. No borra nada: quedan como retirados, dejan de contar y
// las solicitudes que dieron por hechas vuelven a esperar. Solo lo propio, y solo vistos buenos: retirar un reparo quitaría de
// en medio la revisión, así que se cierra con Resolve. Un agente no retira lo que la cuenta dio como persona.
func (s *Service) WithdrawOK(ctx context.Context, p conv.Project, jigdProject string, tx uint64, actor conv.Actor) error {
	if actor.UserID == nil {
		return ErrNothingToWithdraw
	}
	if err := s.conv.Writable(ctx, sub(p, tx)); err != nil {
		return err
	}
	if err := s.conv.Charge(ctx, actor, p.ID, 0); err != nil {
		return err
	}
	rows, err := s.q.WithdrawOkReviews(ctx, store.WithdrawOkReviewsParams{ProjectID: p.ID, Tx: int64(tx), ReviewerID: *actor.UserID, OnlyAgent: actor.Kind == "agent"})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return ErrNothingToWithdraw
	}
	// Ya están retirados: lo que sigue sale aunque quien lo pidió se haya ido.
	bg := context.WithoutCancel(ctx)
	ids := make([]uuid.UUID, 0, len(rows))
	var copied *store.LandReview
	for i, r := range rows {
		ids = append(ids, r.ID)
		if r.JigNoteID != nil {
			copied = &rows[i]
		}
	}
	if err := s.q.ReopenReviewRequests(bg, store.ReopenReviewRequestsParams{ProjectID: p.ID, ReviewIds: ids}); err != nil {
		slog.Warn("no se pudo reabrir la solicitud de revisión", "tx", tx, "error", err)
	}
	if err := s.conv.RecordEvent(bg, sub(p, tx), actor, "review_withdrawn", map[string]any{"review": ids[0].String()}); err != nil {
		slog.Warn("la retirada del visto bueno no quedó en la conversación", "tx", tx, "error", err)
	}
	if s.Jig != nil && copied != nil { // jig no deja borrar la nota del visto bueno: se añade otra que lo dice
		_, link := s.jigNote(p, tx, copied.ID, "ok", "user")
		jctx, cancel := jigContext(ctx)
		defer cancel()
		if _, err := s.Jig.Note(jctx, jigdProject, tx, "info", "Visto bueno retirado"+link[strings.Index(link, ": "):], actor.Name); err != nil {
			slog.Warn("no se pudo anotar en jig la retirada del visto bueno", "tx", tx, "error", err)
		}
	}
	return nil
}

// Item es una revisión lista para pintar.
type Item struct {
	ID         uuid.UUID
	State      string
	Reviewer   string
	ReviewerID *uuid.UUID // la cuenta que revisó; nil si solo se sabe el nombre
	AgentKind  bool
	// Responsible es quien responde por el agente que revisó: el handle de la persona o, si es de la organización del
	// proyecto, su nombre corto. Vacío si no es un agente o no se sabe.
	Responsible string
	HTML        string
	Raw         string
	At          time.Time
	Open        bool
	ResolvedBy  string
	ResolvedAt  *time.Time
	Resolution  string
	WithdrawnAt *time.Time // visto bueno retirado por quien lo dio: ya no cuenta
	JigNoteID   string     // su nota en jig; "" si quedó solo aquí
	// Eliminados para siempre (conv/purga_resenas.go).
	BodyPurged, ResolutionPurged bool
}

// List devuelve todas las revisiones de un land, de la más vieja a la más nueva. Las páginas y la API usan las lecturas
// paginadas (pagina.go).
func (s *Service) List(ctx context.Context, p conv.Project, tx uint64) ([]Item, error) {
	rows, err := s.q.ListReviews(ctx, store.ListReviewsParams{ProjectID: p.ID, Tx: int64(tx)})
	if err != nil {
		return nil, err
	}
	return s.items(ctx, p, rows), nil
}

// items pinta las filas de unas revisiones.
func (s *Service) items(ctx context.Context, p conv.Project, rows []store.LandReview) []Item {
	var texts []string
	for _, r := range rows {
		texts = append(texts, r.Body, r.Resolution)
	}
	res := s.conv.NewResolver(ctx, p, texts...)
	out := make([]Item, 0, len(rows))
	backs := map[uuid.UUID]string{}
	for _, r := range rows {
		responsible := ""
		if r.ReviewerKind == "agent" && r.ReviewerID != nil {
			name, ok := backs[*r.ReviewerID]
			if !ok {
				name = s.responsibleName(ctx, p.OrgID, *r.ReviewerID)
				backs[*r.ReviewerID] = name
			}
			responsible = name
		}
		html, _ := md.RenderRichWith([]byte(r.Body), res, md.RichOptions{Ctx: ctx, IDPrefix: "rv-" + r.ID.String() + "-"})
		it := Item{ID: r.ID, State: r.State, Reviewer: r.ReviewerName, ReviewerID: r.ReviewerID, AgentKind: r.ReviewerKind == "agent", Responsible: responsible, HTML: html, Raw: r.Body, At: r.CreatedAt.Time,
			Open: r.State == "concern" && !r.ResolvedAt.Valid, Resolution: r.Resolution,
			BodyPurged: r.BodyPurgedAt.Valid, ResolutionPurged: r.ResolutionPurgedAt.Valid}
		if r.JigNoteID != nil {
			it.JigNoteID = *r.JigNoteID
		}
		if r.WithdrawnAt.Valid {
			t := r.WithdrawnAt.Time
			it.WithdrawnAt = &t
		}
		if r.ResolvedAt.Valid {
			t := r.ResolvedAt.Time
			it.ResolvedAt = &t
			if r.ResolvedBy != nil {
				it.ResolvedBy = *r.ResolvedBy
			}
		}
		out = append(out, it)
	}
	return out
}

// responsibleName es quien responde por el agente agent. Una organización solo se nombra si es la del proyecto (org), que
// quien lo lee ya conoce.
func (s *Service) responsibleName(ctx context.Context, org, agent uuid.UUID) string {
	a, err := s.q.GetUser(ctx, agent)
	if err != nil {
		return ""
	}
	if a.ResponsibleUserID != nil {
		if u, err := s.q.GetUser(ctx, *a.ResponsibleUserID); err == nil {
			return u.Handle
		}
	} else if a.ResponsibleOrgID != nil && *a.ResponsibleOrgID == org {
		if o, err := s.q.GetOrg(ctx, org); err == nil {
			return o.Slug
		}
	}
	return ""
}

// Summary es el estado de revisión de un land. OK y Resolved son solo de personas: el visto bueno de un agente va aparte
// (AgentOK) y no deja el cambio «revisado». Resolved tampoco cuenta los reparos de quien tiene parte: resueltos, el cambio sigue
// sin revisar por otra persona. Los reparos abiertos (Open) cuentan los ponga quien los ponga.
type Summary struct{ OK, Open, Resolved, AgentOK int }

// State resume en una palabra: sin-revisar, revisado, con-reparos o reparos-resueltos.
func (s Summary) State() string {
	switch {
	case s.Open > 0:
		return "con-reparos"
	case s.OK > 0:
		return "revisado"
	case s.Resolved > 0:
		return "reparos-resueltos"
	}
	return "sin-revisar"
}

// Label es el texto para la persona.
func (s Summary) Label() string { return s.LabelIn(textos.ProyectoBaseBEnEspanol) }

// LabelIn es Label en el idioma de ctx.
func (s Summary) LabelIn(ctx context.Context) string {
	switch s.State() {
	case "con-reparos":
		return textos.ProyectoBaseBConReparos.T(ctx, s.Open)
	case "revisado":
		return textos.ProyectoBaseBRevisado.T(ctx)
	case "reparos-resueltos":
		return textos.ProyectoBaseBReparosResueltos.T(ctx)
	}
	if s.AgentOK > 0 {
		return textos.ProyectoBaseBSoloAgente.T(ctx)
	}
	return textos.ProyectoBaseBSinRevisar.T(ctx)
}

// Summaries calcula el estado de revisión de varios lands.
func (s *Service) Summaries(ctx context.Context, p conv.Project, txs []uint64) (map[uint64]Summary, error) {
	out := map[uint64]Summary{}
	if len(txs) == 0 {
		return out, nil
	}
	ids := make([]int64, len(txs))
	for i, t := range txs {
		ids[i] = int64(t)
	}
	rows, err := s.q.ReviewSummary(ctx, store.ReviewSummaryParams{ProjectID: p.ID, Column2: ids})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[uint64(r.Tx)] = Summary{OK: int(r.Ok), Open: int(r.OpenConcerns), Resolved: int(r.ResolvedConcerns), AgentOK: int(r.AgentOk)}
	}
	return out, nil
}

// OpenConcerns lista los reparos abiertos del proyecto, los más nuevos primero.
func (s *Service) OpenConcerns(ctx context.Context, p conv.Project, limit int) ([]store.LandReview, error) {
	return s.q.ListOpenConcerns(ctx, store.ListOpenConcernsParams{ProjectID: p.ID, Limit: int32(limit)})
}
