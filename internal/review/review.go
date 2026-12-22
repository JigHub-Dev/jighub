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
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/autoria"
	"jighub/internal/conv"
	"jighub/internal/md"
	"jighub/internal/store"
)

// Errores.
var (
	ErrState    = errors.New("el estado de la revisión debe ser ok o concern")
	ErrNeedBody = errors.New("explica el reparo: qué ves y qué esperabas")
	ErrNoLand   = errors.New("ese cambio no existe en el tronco")
	ErrNotOpen  = errors.New("ese reparo ya está resuelto o no existe")
	// ErrNotYourConcern: lo que actúa como agente intentó cerrar un reparo que no puso él (Resolve).
	ErrNotYourConcern = errors.New("un agente solo cierra los reparos que puso él: en este contesta en la conversación del cambio («corregido en @N»), eso avisa a quien lo puso y lo cierra esa persona o agente, u otra persona con permiso")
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
func (s *Service) jigNote(p conv.Project, tx uint64, id uuid.UUID, state string) (kind, text string) {
	kind, text = "review-ok", "Visto bueno"
	if state == "concern" {
		kind, text = "review-concern", "Con reparos"
	}
	return kind, text + ": " + strings.TrimRight(s.BaseURL, "/") + p.Base() + "/cambio/" + strconv.FormatUint(tx, 10) + "/revision#rev-" + id.String()
}

// New crea el servicio.
func New(q store.Querier, c *conv.Service) *Service { return &Service{q: q, conv: c} }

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
	if state != "ok" && state != "concern" {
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
		jk, text := s.jigNote(p, tx, r.ID, state)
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

// Item es una revisión lista para pintar.
type Item struct {
	ID         uuid.UUID
	State      string
	Reviewer   string
	ReviewerID *uuid.UUID // la cuenta que revisó; nil si solo se sabe el nombre
	AgentKind  bool
	HTML       string
	Raw        string
	At         time.Time
	Open       bool
	ResolvedBy string
	ResolvedAt *time.Time
	Resolution string
	JigNoteID  string // su nota en jig; "" si quedó solo aquí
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
	for _, r := range rows {
		html, _ := md.RenderRichWith([]byte(r.Body), res, md.RichOptions{Ctx: ctx, IDPrefix: "rv-" + r.ID.String() + "-"})
		it := Item{ID: r.ID, State: r.State, Reviewer: r.ReviewerName, ReviewerID: r.ReviewerID, AgentKind: r.ReviewerKind == "agent", HTML: html, Raw: r.Body, At: r.CreatedAt.Time,
			Open: r.State == "concern" && !r.ResolvedAt.Valid, Resolution: r.Resolution,
			BodyPurged: r.BodyPurgedAt.Valid, ResolutionPurged: r.ResolutionPurgedAt.Valid}
		if r.JigNoteID != nil {
			it.JigNoteID = *r.JigNoteID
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

// Summary es el estado de revisión de un land. Resolved no cuenta los reparos de quien tiene parte: resueltos, el cambio sigue sin
// revisar por otra persona.
type Summary struct{ OK, Open, Resolved int }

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
func (s Summary) Label() string {
	switch s.State() {
	case "con-reparos":
		if s.Open == 1 {
			return "Con 1 reparo"
		}
		return "Con " + strconv.Itoa(s.Open) + " reparos"
	case "revisado":
		return "Revisado"
	case "reparos-resueltos":
		return "Reparos resueltos"
	}
	return "Sin revisar por otra persona"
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
		out[uint64(r.Tx)] = Summary{OK: int(r.Ok), Open: int(r.OpenConcerns), Resolved: int(r.ResolvedConcerns)}
	}
	return out, nil
}

// OpenConcerns lista los reparos abiertos del proyecto, los más nuevos primero.
func (s *Service) OpenConcerns(ctx context.Context, p conv.Project, limit int) ([]store.LandReview, error) {
	return s.q.ListOpenConcerns(ctx, store.ListOpenConcernsParams{ProjectID: p.ID, Limit: int32(limit)})
}
