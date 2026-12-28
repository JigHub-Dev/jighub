package conv

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/nombres"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// redactApproval aplica authz.MembersOnly a un evento de unión o de aprobación de zona.
func redactApproval(ev *Event, v Viewer) {
	for k, sees := range map[string]bool{"approval": v.Member, "approved_by": v.Member, "by": v.Member, "message": v.Member, "reason": v.Member || v.ProposalAuthor} {
		if text, ok := ev.Data[k].(string); ok {
			ev.Data[k] = authz.MembersOnly(sees, text)
		}
	}
	// La unión que aún espera no está en el tronco: quién la pidió no es público.
	if ev.Kind == "proposal_merge_pending" || (strings.HasPrefix(ev.Kind, "proposal_automerge") || strings.HasPrefix(ev.Kind, "proposal_backport")) && ev.Actor.Kind != "system" {
		ev.Actor.Name = authz.MembersOnly(v.Member, ev.Actor.Name)
	}
}

// Viewer es quien mira: sirve para marcar «mías» las reacciones y decir qué comentarios puede editar. Admin es
// quien puede tocar lo ajeno (lo decide la capa web con Can()).
type Viewer struct {
	UserID *uuid.UUID
	Admin  bool
	// Autolinks son las referencias automáticas del proyecto si quien arma la página ya las leyó; nil: se leen al armar.
	Autolinks *[]md.Autolink
	// SinIssues es que el proyecto tiene la sección Issues apagada: lo subido a un issue no se entrega (imagenes.go).
	SinIssues bool
	// EditsDescription es quien puede reescribir la descripción del sujeto aunque no la haya escrito él (lo decide la
	// capa web: en un cambio, quien puede entrar cambios). Marca CanEdit en la descripción, y con eso sus casillas.
	EditsDescription bool
	// FixedDescription es quien no puede reescribirla aunque la haya escrito (un issue bloqueado, D36).
	FixedDescription bool
	// FixedComments es quien puede borrar sus comentarios aquí, pero no editarlos (D36).
	FixedComments bool
	// Frozen es quien está bloqueado en el proyecto: lee lo suyo, pero ni lo edita ni lo borra.
	Frozen bool
	// SubTasks son, en un issue, sus sub-issues: la casilla de la descripción que empieza por «#N» de uno de ellos se ve marcada
	// si está cerrado, sin tocar el texto.
	SubTasks []md.SubTask
	// ConvertTask es a dónde se envía «convertir en sub-issue» una casilla de la descripción (vacío: quien mira no puede).
	ConvertTask string
	// HasRole es quien tiene un rol asignado en el proyecto (lo decide la capa web): ve las versiones anteriores ajenas.
	HasRole bool
	// Moderator ve lo oculto por moderación, con su motivo; el resto solo ve que hubo algo (moderation.go).
	Moderator bool
	// ApplySuggestions es quien puede aplicar las sugerencias de este sujeto (lo decide la capa web): pone el botón en cada
	// bloque suggestion de un hilo sin resolver.
	ApplySuggestions bool
	// ApplyBlocked dice por qué aquí no puede aplicarse una sugerencia sobre un cambio del tronco («» si se puede); own: la
	// escribió quien mira. nil: nada lo impide. En una propuesta aplicar solo crea una versión, y no se consulta.
	ApplyBlocked func(own bool) string
	// Version es la versión de la propuesta que se está mirando (0 fuera de una propuesta): va en el botón de aplicar.
	Version int
	// Member es quien es miembro del proyecto: ve lo interno de las aprobaciones de zona en la línea de tiempo.
	Member bool
	// ProposalAuthor es quien escribió la propuesta que se mira, o responde por el agente que la escribió: ve el motivo de un
	// rechazo aunque no sea miembro.
	ProposalAuthor bool
}

// Author es quien escribió algo.
type Author struct {
	Kind, Name string
	ID         *uuid.UUID `json:"-"` // la cuenta que firmó; nil si solo se sabe el nombre
}

// Reaction es una reacción con su cuenta.
type Reaction struct {
	Emoji Emoji
	Count int
	Mine  bool
	Who   []string
}

// CommentAnchor es la ubicación de un comentario por línea o, con Line 0, sobre un archivo entero.
type CommentAnchor struct {
	Tx    uint64
	Path  string
	Side  string
	Start int // primera línea de un rango; 0, una sola línea
	Line  int // la línea comentada, o la última del rango
	Ctx   []CtxLine
}

// WholeFile dice si el comentario es sobre el archivo entero, sin línea.
func (a *CommentAnchor) WholeFile() bool { return a.Line == 0 }

// First es la primera línea comentada.
func (a *CommentAnchor) First() int {
	if a.Start > 0 && a.Start < a.Line {
		return a.Start
	}
	return a.Line
}

// Comment es un comentario listo para pintar: el markdown ya convertido a HTML seguro.
type Comment struct {
	ID        uuid.UUID
	Author    Author
	HTML      string
	Raw       string
	CreatedAt time.Time
	EditedAt  *time.Time
	Rev       int
	Deleted   bool
	Reactions []Reaction
	CanEdit   bool
	CanDelete bool // como CanEdit, salvo que se puede borrar lo que ya no se deja editar (Viewer.FixedComments)
	Anchor    *CommentAnchor
	// Tasks cuenta las casillas `- [ ]` del texto («2 de 5 tareas»). Total 0 si no hay.
	Tasks  md.TaskCount
	Hidden *Hidden // oculto por moderación; sin texto ni motivo para quien no modera
	// Pending: comentario de una revisión por lotes que su autor aún no envió; solo él lo recibe (lote.go).
	Pending bool
	Mine    bool // lo escribió quien mira
	Unseen  bool // llegó desde la última visita de quien mira (la web, internal/visitas)
	// De un borrado: quién lo borró, cuándo y si quien mira puede leer su texto en el historial (ReadsText).
	DeletedBy  string
	DeletedAt  time.Time
	CanHistory bool
	Purged     bool // borrado y ya eliminado: no queda texto
}

// Thread es un hilo: su comentario raíz y las respuestas.
type Thread struct {
	Root       Comment
	Replies    []Comment
	Resolved   bool
	ResolvedBy string
	// Outdated: la línea que comentaba ya no está en la versión actual de la propuesta (lo pone quien sitúa los hilos en el diff).
	Outdated bool
	// De una lectura paginada (pagina.go): cuántas respuestas no se cargaron y dónde faltan.
	Omitted int
	Gaps    []ReplyGap
}

// Event es una entrada de la línea de tiempo que no es un comentario.
type Event struct {
	ID    int64
	Kind  string
	Actor Author
	At    time.Time
	Data  map[string]any
}

// Backlink es una referencia de otro objeto hacia este.
type Backlink struct {
	At            time.Time
	Label         string // «@14», «#7», «acuario@3»
	Href          string
	Title         string
	KindLabel     string // «cambio», «issue»
	OtherProj     string // nombre del proyecto si no es el mismo
	FromComment   bool   // escrita en un comentario o en una descripción, no en el motivo de un cambio
	InDescription bool
}

// Entry es una entrada de la línea de tiempo: un hilo, un evento, una referencia entrante o un tramo sin cargar.
type Entry struct {
	At     time.Time
	Thread *Thread
	Event  *Event
	Back   *Backlink
	More   *More
}

// Conversation es todo lo que la página de un objeto necesita.
type Conversation struct {
	Subject     Subject
	Description Comment // vacío (HTML == "") si no se escribió
	DescID      uuid.UUID
	Entries     []Entry
	Lines       []Thread // hilos por línea, por archivo y posición
	Count       int      // comentarios vivos, sin contar descripción
	OpenLines   int
	Lock        *Lock // el hilo está bloqueado (moderation.go)
	Moderator   bool  // quien mira modera: ve lo oculto y comenta aunque esté bloqueado
	// Pending: cuántos comentarios pendientes (revisión por lotes sin enviar) tiene quien mira. Están en Lines, con Root.Pending,
	// y no cuentan en Count ni OpenLines ni salen en Entries.
	Pending int
}

// Load arma la conversación de un sujeto: comentarios en hilos, eventos, referencias entrantes y reacciones, con el
// markdown ya convertido. La trae entera: las páginas y la API usan las lecturas paginadas (pagina.go).
func (s *Service) Load(ctx context.Context, sub Subject, v Viewer) (Conversation, error) {
	if err := s.subjectOK(sub); err != nil {
		return Conversation{}, err
	}
	rows, err := s.q.ListComments(ctx, store.ListCommentsParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, Viewer: v.UserID})
	if err != nil {
		return Conversation{}, err
	}
	reacts, err := s.q.ListReactions(ctx, store.ListReactionsParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return Conversation{}, err
	}
	events, err := s.q.ListEvents(ctx, store.ListEventsParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return Conversation{}, err
	}
	wide, _, err := s.readableSources(ctx, sub)
	if err != nil {
		return Conversation{}, err
	}
	backs, err := s.q.ListRefsTo(wide, store.ListRefsToParams{TargetProjectID: sub.Project.ID, TargetKind: sub.Kind, TargetKey: sub.Key})
	if err != nil {
		return Conversation{}, err
	}
	mods, err := s.q.ListConvModeration(ctx, store.ListConvModerationParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return Conversation{}, err
	}
	return s.assemble(ctx, sub, v, convData{rows: rows, reacts: reacts, events: events, backs: backs, mods: mods}), nil
}

// convData son las filas con las que se arma una conversación, entera o una parte.
type convData struct {
	rows   []store.ConvComment // por created_at, id
	reacts []store.ListReactionsRow
	events []store.ConvEvent
	backs  []store.ListRefsToRow
	mods   []store.ConvModeration
}

func (s *Service) assemble(ctx context.Context, sub Subject, v Viewer, d convData) Conversation {
	rows, reacts, events, backs, mods := d.rows, d.reacts, d.events, d.backs, d.mods
	var texts []string
	for _, c := range rows {
		if !c.DeletedAt.Valid {
			texts = append(texts, c.Body)
		}
	}
	res := s.newResolver(ctx, sub.Project, v.Autolinks, texts...)

	byComment := map[uuid.UUID][]store.ListReactionsRow{}
	for _, r := range reacts {
		byComment[r.CommentID] = append(byComment[r.CommentID], r)
	}
	conv := Conversation{Subject: sub, Moderator: v.Moderator}
	hidden := map[uuid.UUID]store.ConvModeration{}
	for _, m := range mods {
		switch {
		case m.Kind == "hidden" && m.CommentID != nil:
			hidden[*m.CommentID] = m
		case m.Kind == "locked":
			conv.Lock = &Lock{Reason: m.Reason, By: m.ByName, At: m.CreatedAt.Time}
		}
	}
	var creator *uuid.UUID
	var createdKnown bool
	subjectCreator := func() *uuid.UUID {
		if !createdKnown {
			creator, createdKnown = s.creator(ctx, sub.Project.ID, sub.Kind, sub.Key), true
		}
		return creator
	}
	render := func(c store.ConvComment) Comment {
		out := s.comment(ctx, c, res, byComment[c.ID], v)
		m, isHidden := hidden[c.ID]
		if out.Deleted || c.EditedAt.Valid {
			writer := c.AuthorID
			if c.Role == "description" {
				if by := subjectCreator(); by != nil {
					writer = by
				}
			}
			out.CanHistory = ReadsVersions(c, isHidden, v, writer) || s.readsAsResponsible(ctx, c, isHidden, v, writer)
		}
		if isHidden {
			out.Hidden = &Hidden{Reason: m.Reason, By: m.ByName, At: m.CreatedAt.Time}
			if !v.Moderator { // el texto no sale del servidor para quien no modera
				out.HTML, out.Raw, out.Reactions, out.CanEdit, out.CanDelete, out.Tasks = "", "", nil, false, false, md.TaskCount{}
				out.Hidden = &Hidden{At: m.CreatedAt.Time}
			}
		}
		return out
	}

	threads := map[uuid.UUID]*Thread{}
	var order []*Thread
	for _, c := range rows {
		switch {
		case c.Role == "description":
			conv.DescID = c.ID
			conv.Description = render(c)
		case c.ThreadID == nil:
			t := &Thread{Root: render(c), Resolved: c.ResolvedAt.Valid}
			if c.ResolvedBy != nil {
				t.ResolvedBy = *c.ResolvedBy
			}
			threads[c.ID] = t
			order = append(order, t)
		}
	}
	for _, c := range rows {
		if c.ThreadID == nil {
			continue
		}
		// Un borrado solo deja hueco a quien puede leer su texto: es su camino al historial.
		if t := threads[*c.ThreadID]; t != nil {
			if r := render(c); !r.Deleted || r.CanHistory {
				t.Replies = append(t.Replies, r)
			}
		}
	}
	for _, t := range order {
		if t.Root.Pending { // un borrador del propio lector: aparece en el diff, no en la conversación
			conv.Pending++
			conv.Lines = append(conv.Lines, *t)
			continue
		}
		if t.Root.Deleted && len(t.Replies) == 0 && !t.Root.CanHistory {
			continue
		}
		live := 0
		if !t.Root.Deleted {
			live++
		}
		for _, r := range t.Replies {
			if !r.Deleted {
				live++
			}
		}
		conv.Count += live
		if t.Root.Anchor != nil {
			conv.Lines = append(conv.Lines, *t)
			if !t.Resolved && (live > 0 || !t.Root.Deleted) {
				conv.OpenLines++
			}
		}
		conv.Entries = append(conv.Entries, Entry{At: t.Root.CreatedAt, Thread: t})
	}
	var mergedAs []string // los @N con que se unió esta propuesta
	for _, e := range events {
		ev := Event{ID: e.ID, Kind: e.Kind, Actor: Author{Kind: e.ActorKind, Name: e.ActorName}, At: e.CreatedAt.Time, Data: map[string]any{}}
		_ = json.Unmarshal(e.Data, &ev.Data)
		if strings.HasPrefix(ev.Kind, "proposal_merge") || strings.HasPrefix(ev.Kind, "proposal_automerge") || strings.HasPrefix(ev.Kind, "proposal_backport") {
			redactApproval(&ev, v)
		}
		if ev.Kind == "linked" || ev.Kind == "unlinked" {
			s.redactLink(ctx, sub.Project, ev.Data)
		}
		// Los títulos anteriores son versiones de un texto: misma regla que las de una descripción.
		if ev.Kind == "renamed" && !v.HasRole && !v.Moderator {
			if by := subjectCreator(); by == nil || v.UserID == nil || *by != *v.UserID {
				ForgetTitles(ev.Data)
			}
		}
		if tx, ok := ev.Data["tx"].(float64); ok && ev.Kind == "proposal_merged" {
			mergedAs = append(mergedAs, strconv.FormatFloat(tx, 'f', 0, 64))
		}
		conv.Entries = append(conv.Entries, Entry{At: ev.At, Event: &ev})
	}
	var readable []store.ListRefsToRow
	for _, b := range backs {
		if !CanRead(seeing(ctx, b.SourceOrgID), sub.Project.ID, b.ProjectID) {
			continue // la referencia viene de un proyecto que quien mira no puede leer
		}
		// El cambio con que se unió la nombra en su motivo: ya lo dice «unió la propuesta como @N».
		if b.SourceKind == "land" && b.CommentID == nil && b.ProjectID == sub.Project.ID && slices.Contains(mergedAs, b.SourceKey) {
			continue
		}
		readable = append(readable, b)
	}
	for _, b := range s.backlinks(ctx, sub, readable) {
		conv.Entries = append(conv.Entries, Entry{At: b.At, Back: b})
	}
	sort.SliceStable(conv.Entries, func(i, j int) bool { return conv.Entries[i].At.Before(conv.Entries[j].At) })
	return conv
}

// redactLink quita el destino de un «linked» que apunta a un proyecto que quien mira no puede leer (o que ya no se encuentra)
// y deja la marca `hidden`: la línea de tiempo la ve más gente que la que puso el enlace.
func (s *Service) redactLink(ctx context.Context, own Project, data map[string]any) {
	target, has := data["target"].(string)
	if !has {
		return
	}
	// Lo que no se entiende no se enseña.
	org, project, ok := parseShortRef(target)
	// Con otra organización delante no se busca el proyecto en la propia (no hay referencias entre organizaciones): se oculta.
	if ok && (org == "" || org == s.orgSlug(ctx, own)) {
		if project == "" || nombres.SameProject(project, own.Slug) {
			return
		}
		p, err := s.q.ProjectBySlug(ctx, store.ProjectBySlugParams{OrgID: own.OrgID, Slug: project})
		if err == nil && CanRead(ctx, own.ID, p.ID) {
			return
		}
	}
	delete(data, "target")
	data["hidden"] = true
}

// orgSlug es el nombre de la organización del proyecto; «» si no se pudo saber.
func (s *Service) orgSlug(ctx context.Context, p Project) string {
	if p.OrgSlug != "" {
		return p.OrgSlug
	}
	o, err := s.q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return ""
	}
	return o.Slug
}

// backlinks arma las citas entrantes rows, con los títulos pedidos de una vez por proyecto y tipo.
func (s *Service) backlinks(ctx context.Context, sub Subject, rows []store.ListRefsToRow) []*Backlink {
	want := asks{}
	for _, b := range rows {
		want.add(seeing(ctx, b.SourceOrgID), b.ProjectID, b.SourceKind, b.SourceKey)
	}
	titles := s.titles(want)
	out := make([]*Backlink, 0, len(rows))
	for _, b := range rows {
		bl := s.backlink(sub, b)
		bl.Title = titles[askKey{b.ProjectID, b.SourceKind}][b.SourceKey]
		out = append(out, bl)
	}
	return out
}

// backlink es la cita sin su título (backlinks).
func (s *Service) backlink(sub Subject, b store.ListRefsToRow) *Backlink {
	k, ok := s.KindOf(b.SourceKind)
	if !ok {
		return &Backlink{At: b.CreatedAt.Time, Label: b.SourceKind + " " + b.SourceKey}
	}
	bl := &Backlink{At: b.CreatedAt.Time, Label: k.Ref(b.SourceKey), KindLabel: k.Label, FromComment: b.CommentID != nil, InDescription: b.InDescription}
	bl.Href = "/" + sub.Project.OrgSlug + "/" + b.SourceSlug + k.Path(b.SourceKey)
	if b.ProjectID != sub.Project.ID {
		bl.Label = b.SourceSlug + bl.Label
		bl.OtherProj = b.SourceName
		if sub.Project.OrgID != uuidNil && b.SourceOrgID != sub.Project.OrgID {
			bl.Label = b.SourceOrg + "/" + bl.Label
			bl.Href = "/" + b.SourceOrg + "/" + b.SourceSlug + k.Path(b.SourceKey)
		}
	}
	return bl
}

func (s *Service) comment(ctx context.Context, c store.ConvComment, res *Resolver, reacts []store.ListReactionsRow, v Viewer) Comment {
	c.Body = s.descripcionVista(ctx, c, c.Body)
	out := Comment{ID: c.ID, Author: Author{Kind: c.AuthorKind, Name: c.AuthorName, ID: c.AuthorID}, CreatedAt: c.CreatedAt.Time, Rev: int(c.Rev), Deleted: c.DeletedAt.Valid, Pending: c.PendingBy != nil, Purged: c.PurgedAt.Valid}
	if c.EditedAt.Valid {
		t := c.EditedAt.Time
		out.EditedAt = &t
	}
	mine := c.AuthorID != nil && v.UserID != nil && *c.AuthorID == *v.UserID
	out.Mine = mine
	if c.DeletedAt.Valid {
		out.DeletedAt = c.DeletedAt.Time
		if c.DeletedBy != nil {
			out.DeletedBy = *c.DeletedBy
		}
	}
	own := !out.Deleted && !v.Frozen && (mine || v.Admin || (c.Role == "description" && v.EditsDescription)) && c.AuthorKind != "system"
	if c.Role == "description" {
		out.CanEdit = own && !v.FixedDescription
	} else {
		out.CanEdit, out.CanDelete = own && !v.FixedComments, own
	}
	if !out.Deleted && c.Body != "" {
		out.Raw = c.Body
		out.Tasks, _ = md.Tasks(ctx, []byte(c.Body)) // si no se pudo leer, sin casillas que marcar
		o := md.RichOptions{Ctx: ctx, IDPrefix: "c-" + c.ID.String() + "-"}
		if out.CanEdit && out.Tasks.Total > 0 {
			o.Tasks = &md.TaskForm{ID: TaskFormID(c.ID), Action: res.proj.Base() + "/comentarios/" + c.ID.String() + "/tarea", Rev: out.Rev}
			if c.Role == "description" {
				o.Tasks.Convert = v.ConvertTask
			}
		}
		if c.Role == "description" && len(v.SubTasks) > 0 && out.Tasks.Total > 0 {
			o.Subs = v.SubTasks
			out.Tasks = linkedCount(ctx, c.Body, out.Tasks, v.SubTasks)
		}
		o.Suggest = suggestFor(c)
		if o.Suggest != nil {
			o.Suggest.Lang = string(idioma.Actual(ctx))
		}
		if o.Suggest != nil && v.ApplySuggestions && !c.ResolvedAt.Valid && c.PendingBy == nil {
			if k, ok := s.KindOf(c.SubjectKind); ok {
				// El botón manda lo que se ve: la revisión del comentario y, en una propuesta, su versión.
				o.Suggest.Apply = res.proj.Base() + k.Path(c.SubjectKey) + "/sugerencia/" + c.ID.String() + "?rev=" + strconv.Itoa(out.Rev)
				if v.Version > 0 {
					o.Suggest.Apply += "&version=" + strconv.Itoa(v.Version)
				}
				if c.SubjectKind == "land" {
					o.Suggest.Note = textos.IssuesDConvAlAplicar.T(ctx)
					if v.ApplyBlocked != nil {
						o.Suggest.Blocked = v.ApplyBlocked(mine)
					}
				}
			}
		}
		// Sin hueco para pintar llega el texto plano (md.ErrBusy): se enseña igual.
		if html, _ := md.RenderRichWith([]byte(c.Body), res, o); html != "" {
			// La conversación de un cambio se ve en varias páginas, a distinta altura: la ruta relativa no vale en ellas.
			if c.SubjectKind == landSubject {
				base := `="` + res.proj.Base() + `/cambio/-/`
				html = strings.ReplaceAll(strings.ReplaceAll(html, `="-/imagen/`, base+`imagen/`), `="-/archivo/`, base+`archivo/`)
			}
			out.HTML = html
		}
	}
	if c.AnchorPath != nil && c.AnchorLine != nil && c.AnchorSide != nil {
		a := &CommentAnchor{Path: *c.AnchorPath, Side: *c.AnchorSide, Line: int(*c.AnchorLine)}
		if c.AnchorTx != nil {
			a.Tx = uint64(*c.AnchorTx)
		}
		if c.AnchorStart != nil {
			a.Start = int(*c.AnchorStart)
		}
		_ = json.Unmarshal(c.AnchorCtx, &a.Ctx)
		out.Anchor = a
	}
	for _, e := range Emojis {
		r := Reaction{Emoji: e}
		for _, x := range reacts {
			if x.Emoji != e.Key {
				continue
			}
			r.Count++
			r.Who = append(r.Who, x.Handle)
			if v.UserID != nil && x.UserID == *v.UserID {
				r.Mine = true
			}
		}
		if r.Count > 0 {
			out.Reactions = append(out.Reactions, r)
		}
	}
	return out
}

// linkedCount cuenta las casillas como se ven: una enlazada a un sub-issue está hecha si el sub-issue está cerrado.
func linkedCount(ctx context.Context, body string, count md.TaskCount, subs []md.SubTask) md.TaskCount {
	tasks, err := md.TaskList(ctx, []byte(body))
	if err != nil || len(tasks) != count.Total {
		return count
	}
	count.Done = 0
	for _, t := range tasks {
		done := t.Checked
		if closed, ok := md.SubState(subs, t.Item); ok {
			done = closed
		}
		if done {
			count.Done++
		}
	}
	return count
}

// ForgetTitles quita de los datos de un «renamed» los títulos y las marcas de eliminados: quien no puede ver títulos
// anteriores solo sabe que el título cambió.
func ForgetTitles(data map[string]any) {
	for _, k := range []string{"from", "to", "from_purged", "to_purged"} {
		delete(data, k)
	}
}

// Revision es una versión anterior de un comentario.
type Revision struct {
	ID     int64
	Rev    int
	Action string // edit | delete
	By     string
	At     time.Time
	HTML   string
	Raw    string
	// PurgedAt y PurgedBy: el texto de esta versión se eliminó.
	PurgedAt *time.Time
	PurgedBy string
}

// creator es quien abrió el sujeto; nil si no es una cuenta (un cambio del tronco) o no se pudo saber, y entonces nadie
// pasa por autor.
func (s *Service) creator(ctx context.Context, project uuid.UUID, kind, key string) *uuid.UUID {
	n, err := strconv.ParseInt(key, 10, 32)
	if err != nil {
		return nil
	}
	id, err := s.q.SubjectCreator(ctx, store.SubjectCreatorParams{Kind: kind, ProjectID: project, Number: int32(n)})
	if err != nil {
		return nil
	}
	return id
}

// readsAsResponsible: quien responde por el agente que escribió c lee sus versiones como si fueran suyas (Wrote), salvo lo
// oculto, lo reportado y lo pendiente, que no le dan nada. Ante un fallo de lectura, no.
func (s *Service) readsAsResponsible(ctx context.Context, c store.ConvComment, hidden bool, v Viewer, writer *uuid.UUID) bool {
	if hidden || c.PendingBy != nil || v.UserID == nil {
		return false
	}
	agent, err := s.AgentOf(ctx, writer)
	if err != nil || agent == nil {
		return false
	}
	if wrote, err := s.Wrote(ctx, c.ProjectID, *v.UserID, writer, agent); err != nil || !wrote {
		return false
	}
	if reported, err := hasOpenReport(ctx, s.q, c); err != nil || reported {
		return false
	}
	c.AuthorID = v.UserID
	return ReadsVersions(c, hidden, v, v.UserID)
}

// History devuelve las versiones anteriores de un comentario, de la más vieja a la más nueva, si v puede leerlas
// (ReadsVersions); si no, ErrNoText. Poder eliminarlas no deja leerlas.
func (s *Service) History(ctx context.Context, commentID uuid.UUID, proj Project, v Viewer) ([]Revision, error) {
	c, err := s.Comment(ctx, commentID)
	if err != nil {
		return nil, err
	}
	hidden, err := s.IsHidden(ctx, commentID)
	if err != nil {
		return nil, err
	}
	writer := c.AuthorID
	if c.Role == "description" {
		if by := s.creator(ctx, c.ProjectID, c.SubjectKind, c.SubjectKey); by != nil {
			writer = by
		}
	}
	if !ReadsVersions(c, hidden, v, writer) && !s.readsAsResponsible(ctx, c, hidden, v, writer) {
		return nil, ErrNoText
	}
	rows, err := s.q.ListRevisions(ctx, commentID)
	if err != nil {
		return nil, err
	}
	var texts []string
	for _, r := range rows {
		texts = append(texts, r.Body)
	}
	res := s.NewResolver(ctx, proj, texts...)
	out := make([]Revision, 0, len(rows))
	for _, r := range rows {
		rv := Revision{ID: r.ID, Rev: int(r.Rev), Action: r.Action, By: r.ByName, At: r.At.Time}
		if r.PurgedAt.Valid {
			rv.PurgedAt, rv.PurgedBy = &r.PurgedAt.Time, deref(r.PurgedBy)
		} else {
			r.Body = s.descripcionVista(ctx, c, r.Body)
			rv.HTML, _ = md.RenderRichWith([]byte(r.Body), res, md.RichOptions{Ctx: ctx, IDPrefix: "h" + strconv.Itoa(int(r.Rev)) + "-"})
			rv.Raw = r.Body
		}
		out = append(out, rv)
	}
	return out, nil
}

// Comment devuelve un comentario guardado (sin renderizar).
func (s *Service) Comment(ctx context.Context, id uuid.UUID) (store.ConvComment, error) {
	c, err := s.q.GetComment(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// Counts devuelve cuántos comentarios vivos tiene cada clave de un tipo (para las listas).
func (s *Service) Counts(ctx context.Context, proj Project, kind string, keys []string) (map[string]int, error) {
	out := map[string]int{}
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := s.q.CountCommentsBySubject(ctx, store.CountCommentsBySubjectParams{ProjectID: proj.ID, SubjectKind: kind, Column3: keys})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.SubjectKey] = int(r.N)
	}
	return out, nil
}

// RenderMarkdown convierte un texto suelto (la nota de una revisión, una vista previa) con las mismas reglas.
func (s *Service) RenderMarkdown(ctx context.Context, proj Project, text string) string {
	res := s.NewResolver(ctx, proj, text)
	html, err := md.RenderRichWith([]byte(text), res, md.RichOptions{Ctx: ctx, IDPrefix: "vp-"})
	if err != nil && !errors.Is(err, md.ErrBusy) {
		return ""
	}
	return html
}

// Resolver resuelve `@12`, `#7`, `proyecto@3` y `@usuario` de un conjunto de textos con unas pocas consultas (no una
// por referencia) y cumple md.Linker.
type Resolver struct {
	proj   Project
	lands  map[string][2]string
	items  map[string][2]string
	known  map[string]bool   // personas y agentes que existen
	people map[string]bool   // los que tienen cuenta (y por tanto perfil)
	now    map[string]string // nombre escrito de antes → el de ahora (internal/antes)
	auto   []md.Autolink     // referencias automáticas del proyecto
}

// Autolinks cumple md.Autolinker.
func (r *Resolver) Autolinks() []md.Autolink { return r.auto }

// tokKey identifica una referencia por lo escrito antes de la marca (md.Token.Qualifier) y su número.
func tokKey(qualifier string, n uint64) string { return qualifier + "|" + strconv.FormatUint(n, 10) }

// maxResolved son las referencias que un Resolver busca en la base entre todos sus textos (una conversación entera); las que
// pasen se quedan como texto. md.Tokens ya topa las de cada texto.
const maxResolved = 500

// NewResolver mira los textos una sola vez y deja listo a dónde apunta cada referencia.
func (s *Service) NewResolver(ctx context.Context, proj Project, texts ...string) *Resolver {
	return s.newResolver(ctx, proj, nil, texts...)
}

// newResolver es NewResolver con las referencias automáticas ya leídas, si auto no es nil.
func (s *Service) newResolver(ctx context.Context, proj Project, auto *[]md.Autolink, texts ...string) *Resolver {
	r := &Resolver{proj: proj, lands: map[string][2]string{}, items: map[string][2]string{}, known: map[string]bool{}, people: map[string]bool{}, now: map[string]string{}}
	var mine []string // los nombres de la organización; se miran solo si algún texto la escribe con otro
	// Una referencia automática lleva un número: sin ninguna cifra no hace falta preguntar.
	digits := slices.ContainsFunc(texts, func(t string) bool { return strings.ContainsAny(t, "0123456789") })
	if digits && auto != nil {
		r.auto = *auto
	}
	var handles []string
	projects := map[string]store.Project{}
	abroad := map[string]foreignTarget{} // `otra-org/proyecto` → dónde está, preguntado una vez
	// Primero se junta qué hay que buscar; la base se pregunta después, una vez por proyecto y tipo.
	type wanted struct {
		dest   map[string][2]string
		at     string // tokKey
		target Project
		group  askKey
		key    string
	}
	var pending []wanted
	want := asks{}
	seen := map[string]bool{}
	looked := 0
	for _, t := range texts {
		toks, _ := md.Tokens(ctx, []byte(t)) // sin leerlas, md.RenderRichWith tampoco pinta ese texto con formato
		for _, tok := range toks {
			if seen[tok.Key()] {
				continue
			}
			seen[tok.Key()] = true
			if tok.Kind == md.TokMention {
				handles = append(handles, tok.Name)
				continue
			}
			foreign := false // `otra-org/proyecto#7`
			if tok.Org != "" && tok.Org != proj.OrgSlug {
				if mine == nil {
					mine, _ = antes.OrgSlugs(ctx, s.q, proj.OrgID, proj.OrgSlug)
				}
				foreign = !slices.Contains(mine, tok.Org)
				if foreign && tok.Project == "" {
					continue
				}
			}
			if looked == maxResolved {
				continue
			}
			looked++
			target, there := proj, ctx
			if foreign {
				at := tok.Org + "/" + tok.Project
				f, ok := abroad[at]
				if !ok {
					f = s.foreign(ctx, proj, tok.Org, tok.Project)
					abroad[at] = f
				}
				if f.project.ID == uuid.Nil {
					continue
				}
				target, there = f.project, f.ctx
			} else if tok.Project != "" && tok.Project != proj.Slug {
				p, ok := projects[tok.Project]
				if !ok {
					row, err := antes.Project(ctx, s.q, proj.OrgID, tok.Project)
					if err != nil || !CanRead(ctx, proj.ID, row.ID) { // quien no puede leer el otro proyecto ve texto plano
						projects[tok.Project] = store.Project{}
						continue
					}
					projects[tok.Project], p = row, row
				}
				if p.ID == uuid.Nil {
					continue
				}
				target = Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: proj.OrgSlug, Slug: p.Slug}
			}
			kind := "land"
			dest := r.lands
			if tok.Kind == md.TokItem {
				kind, dest = "issue", r.items
			}
			key := strconv.FormatUint(tok.Num, 10)
			want.add(there, target.ID, kind, key)
			pending = append(pending, wanted{dest, tokKey(tok.Qualifier(), tok.Num), target, askKey{target.ID, kind}, key})
		}
	}
	// Todo lo que falta viaja junto (db.Juntas). Lo de otra organización va antes y solo: lleva su propio contexto.
	found := map[askKey]map[string]hit{}
	var reads []func(context.Context) error
	if digits && auto == nil {
		reads = append(reads, func(ctx context.Context) error { r.auto = s.Autolinks(ctx, proj.ID); return nil })
	}
	for g, a := range want {
		if a.ctx != ctx {
			found[g] = s.targets(a.ctx, g.kind, g.project, a.keys)
			continue
		}
		reads = append(reads, func(ctx context.Context) error {
			found[g] = s.targets(ctx, g.kind, g.project, a.keys)
			return nil
		})
	}
	if len(handles) > 0 {
		reads = append(reads, func(ctx context.Context) error {
			if users, err := antes.Users(ctx, s.q, handles); err == nil {
				for written, u := range users {
					r.known[written] = true
					r.people[written] = true
					r.now[written] = u.Handle
				}
			}
			return nil
		}, func(ctx context.Context) error {
			if agents, err := s.q.KnownAgents(ctx, store.KnownAgentsParams{ProjectID: proj.ID, Column2: handles}); err == nil {
				for _, a := range agents {
					r.known[a] = true
				}
			}
			return nil
		})
	}
	_ = db.Juntas(ctx, reads...)
	for _, w := range pending {
		if h, ok := found[w.group][w.key]; ok {
			w.dest[w.at] = [2]string{w.target.Base() + h.kind.Path(w.key), h.title}
		}
	}
	return r
}

// TaskFormID es el id del formulario con el que se marcan las casillas de un comentario o descripción.
func TaskFormID(id uuid.UUID) string { return "tarea-" + id.String() }

// Local cumple md.Local: en qué proyecto se escribe, para acortar las URLs pegadas de este mismo proyecto.
func (r *Resolver) Local() (string, string) { return r.proj.OrgSlug, r.proj.Slug }

// Land cumple md.Linker.
func (r *Resolver) Land(project string, tx uint64) (string, string, bool) {
	v, ok := r.lands[tokKey(project, tx)]
	return v[0], v[1], ok
}

// Item cumple md.Linker.
func (r *Resolver) Item(project string, n uint64) (string, string, bool) {
	v, ok := r.items[tokKey(project, n)]
	return v[0], v[1], ok
}

// Mention cumple md.Linker: quien existe se pinta como mención; una persona o agente con cuenta enlaza a su perfil (/u/{handle}),
// un agente que solo existe en jig (sin cuenta) queda como mención sin enlace.
func (r *Resolver) Mention(name string) (string, bool) {
	if r.people[name] {
		return "/u/" + r.now[name], true
	}
	return "", r.known[name]
}

// suggestFor da a un comentario por línea sobre el lado nuevo lo que hace falta para pintar sus sugerencias: archivo, líneas y el
// texto que tenían, que sale del contexto guardado con el comentario. En el lado viejo (una línea borrada) no se sugiere nada.
func suggestFor(c store.ConvComment) *md.Suggest {
	if c.AnchorPath == nil || c.AnchorLine == nil || c.AnchorSide == nil || *c.AnchorSide != "new" || c.ThreadID != nil {
		return nil
	}
	var ctx []CtxLine
	if json.Unmarshal(c.AnchorCtx, &ctx) != nil {
		return nil
	}
	a := &CommentAnchor{Side: *c.AnchorSide, Line: int(*c.AnchorLine), Ctx: ctx}
	if c.AnchorStart != nil {
		a.Start = int(*c.AnchorStart)
	}
	text, ok := SuggestedText(a)
	if !ok {
		return nil
	}
	return &md.Suggest{Path: *c.AnchorPath, Start: a.Start, Line: a.Line, Original: text}
}

// SuggestedText es el texto de las líneas sobre las que sugiere un comentario anclado al lado nuevo, tal como estaban al
// comentar, unidas con "\n". false si no están guardadas todas.
func SuggestedText(a *CommentAnchor) (string, bool) {
	if a == nil || a.Side != "new" {
		return "", false
	}
	var lines []string
	for _, l := range a.Ctx {
		if l.Sel && l.Op != "-" {
			lines = append(lines, l.Text)
		}
	}
	if len(lines) == 0 || len(lines) != a.Line-a.First()+1 {
		return "", false
	}
	return strings.Join(lines, "\n"), true
}
