package migrate

// Las discusiones (hoy solo de GitHub: docs/diseno/traer-discusiones.md). Se guardan con sus categorías, hilos, respuesta
// marcada, autor como texto («github:usuario»), fechas y estado. Se escriben directamente en la base: no avisan a nadie, no
// procesan menciones ni referencias, no disparan webhooks ni gastan cupos de escritura de nadie. Lo que no entra queda dicho
// en el resumen o en las notas de la migración.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// DiscussionCategory es una categoría de discusión del origen.
type DiscussionCategory struct {
	ID, Name, Slug, Description string
	Answerable                  bool // se marca una respuesta
	// Kind es el tipo de categoría si el origen es otro jighub (un archivo); vacío, se deduce.
	Kind string
}

// DiscussionPoll es la encuesta de una discusión: entra como texto, porque los votos son de cuentas del origen.
type DiscussionPoll struct {
	Question string
	Votes    int
	Options  []DiscussionPollOption
}

// DiscussionPollOption es una opción de encuesta con sus votos.
type DiscussionPollOption struct {
	Text  string
	Votes int
}

// Discussion es una discusión del origen, sin su conversación.
type Discussion struct {
	ID       string // identificador del origen con el que se pide la conversación
	Number   int
	Title    string
	Body     string
	URL      string
	Author   string
	Category DiscussionCategory
	Closed   bool
	Locked   bool
	Labels   []string
	Poll     *DiscussionPoll
	// Comments es cuántos comentarios dice el origen (sin contar respuestas).
	Comments  int
	CreatedAt time.Time
}

// DiscussionComment es un comentario o una respuesta.
type DiscussionComment struct {
	ID        string // único en el origen
	ReplyTo   string // el comentario al que contesta; vacío en la raíz de un hilo
	Author    string
	Body      string
	URL       string
	Answer    bool // es la respuesta marcada
	CreatedAt time.Time
}

// DiscussionThread es la conversación de una discusión, con cada respuesta detrás de su comentario.
type DiscussionThread struct {
	Comments []DiscussionComment
	Hidden   int  // ocultos o borrados en el origen: no se traen
	Cut      bool // pasaba de los topes: se trajeron los primeros
}

// DiscussionSource lo cumple un Provider que sabe traer discusiones.
type DiscussionSource interface {
	// Authenticated dice si hay token: sin él no se pueden leer.
	Authenticated() bool
	// Visibility es la del repositorio: public, internal o private.
	Visibility(ctx context.Context) (string, error)
	// Discussions las entrega de la más antigua a la más nueva; enabled es falso si el repositorio las tiene apagadas.
	Discussions(ctx context.Context, fn func(d Discussion, total int) error) (enabled bool, err error)
	Thread(ctx context.Context, d Discussion) (DiscussionThread, error)
}

const (
	maxDiscussions        = 5000   // discusiones de un proyecto, contando las que ya tenía
	maxDiscussionComments = 100000 // comentarios nuevos en una migración
	maxDiscussionTitle    = 200    // el de la base
	maxDiscussionFoot     = 8 << 10
)

var (
	errDiscussionsOff  = errors.New("las discusiones del proyecto están apagadas o en solo lectura") // idioma: no (informe de la migración)
	errDiscussionsSeen = errors.New("el proyecto es más visible que el origen")                      // idioma: no (informe de la migración)
)

const (
	discussionsOffText  = "No se trajeron: este proyecto tiene las discusiones apagadas o en solo lectura (se cambia en Ajustes → General → Avanzado → Secciones; después repite la migración)" // idioma: no (informe de la migración)
	discussionsSeenText = "No se trajeron: el repositorio de origen es más reservado que este proyecto y sus discusiones quedarían más visibles que allí"                                       // idioma: no (informe de la migración)
)

func visibilityRank(v string) int {
	switch v {
	case authz.VisPublic:
		return 2
	case authz.VisInternal:
		return 1
	}
	return 0 // privado, y también lo que no se conozca
}

// wouldExpose dice si en el proyecto se vería más que en el origen.
func wouldExpose(project, origin string) bool {
	return visibilityRank(project) > visibilityRank(origin)
}

// plainLine deja un texto del origen en una línea, sin caracteres de control ni de los que cambian la dirección, y de como
// mucho n letras.
func plainLine(s string, n int) string {
	s = strings.Map(func(c rune) rune {
		if !unicode.IsPrint(c) {
			return ' '
		}
		return c
	}, strings.ToValidUTF8(s, ""))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

// discussionTitle cumple el tope de la base (de 3 a 200 letras).
func discussionTitle(d Discussion) string {
	t := plainLine(d.Title, maxDiscussionTitle)
	if utf8.RuneCountInString(t) < 3 {
		t = strings.TrimSpace("Discusión #" + itoa(d.Number) + " " + t) // idioma: no (contenido que se guarda en la discusión)
	}
	return t
}

// originLink deja pasar solo una dirección https que no rompa el enlace de markdown.
func originLink(u string) string {
	if !strings.HasPrefix(u, "https://") || strings.ContainsAny(u, " ()<>\"'\\`\r\n\t\x00") {
		return ""
	}
	return u
}

func noNUL(s string) string { return strings.ReplaceAll(s, "\x00", "") }

// discussionBody arma la descripción: el texto con sus referencias neutralizadas, la encuesta si la había y una nota al pie
// con el origen. cut dice que el texto no cabía entero.
func (r *runner) discussionBody(ctx context.Context, d Discussion) (text string, cut bool, err error) {
	orig := noNUL(strings.ReplaceAll(d.Body, "\r\n", "\n"))
	if room := conv.MaxBody - maxDiscussionFoot; len(orig) > room {
		orig, cut = clip(orig, room), true
	}
	body, err := md.Neutralize(ctx, orig)
	if err != nil {
		return "", false, err
	}
	var poll strings.Builder
	if p := d.Poll; p != nil {
		from := "de GitHub" // idioma: no (contenido que se guarda en la discusión)
		if r.m.Provider == ProviderFile {
			from = "original"
		}
		fmt.Fprintf(&poll, "Encuesta %s (%d %s; los votos no se traen como votos): %s\n", from, p.Votes, pluralWord(p.Votes, "voto", "votos"), escMD(plainLine(p.Question, 300))) // idioma: no (contenido que se guarda en la discusión)
		for _, o := range p.Options {
			fmt.Fprintf(&poll, "\n- %s: %d", escMD(plainLine(o.Text, 200)), o.Votes)
		}
	}
	pollText, err := md.Neutralize(ctx, poll.String())
	if err != nil {
		return "", false, err
	}
	link := escMD(r.m.Source + "#" + itoa(d.Number))
	if r.m.Provider == ProviderFile {
		link = "un archivo (allí #" + itoa(d.Number) + ")" // idioma: no (contenido que se guarda en la discusión)
	}
	foot := "Importada de " + link // idioma: no (contenido que se guarda en la discusión)
	if u := originLink(d.URL); u != "" {
		foot = "Importada de [" + link + "](" + u + ")" // idioma: no (contenido que se guarda en la discusión)
	}
	if d.Author != "" {
		foot += ", abierta por " + escMD(plainLine(d.Author, 100)) // idioma: no (contenido que se guarda en la discusión)
	}
	foot += " en " + r.label()
	if day := fmtDay(d.CreatedAt); day != "" {
		foot += " el " + day
	}
	foot += "."
	if len(d.Labels) > 0 {
		names := make([]string, len(d.Labels))
		for i, l := range d.Labels {
			names[i] = "«" + escMD(plainLine(l, 60)) + "»"
		}
		foot += " Etiquetas en " + r.label() + ": " + strings.Join(names, ", ") + "." // idioma: no (contenido que se guarda en la discusión)
	}
	if body != orig {
		foot += fmt.Sprintf(refsNote, r.label())
	}
	if cut {
		foot += " El texto se recortó: el original es más largo." // idioma: no (contenido que se guarda en la discusión)
	}
	parts := []string{}
	if b := strings.TrimSpace(body); b != "" {
		parts = append(parts, b)
	}
	if pollText != "" {
		parts = append(parts, pollText)
	}
	if len(parts) > 0 {
		parts = append(parts, "---")
	}
	parts = append(parts, "*"+foot+"*")
	return issues.TrimBody(strings.Join(parts, "\n\n")), cut, nil
}

// discussionText es un comentario ya armado. cut cuenta los que no cabían enteros.
func (r *runner) discussionTexts(comments []DiscussionComment) (texts []string, cut int, err error) {
	texts = make([]string, len(comments))
	for i, c := range comments {
		full, err := r.commentBody(Comment{Kind: CommentIssue, Author: plainLine(c.Author, 100), Body: noNUL(c.Body), URL: originLink(c.URL)})
		if err != nil {
			return nil, 0, err
		}
		if len(full) > conv.MaxBody {
			cut++
		}
		texts[i] = issues.TrimBody(full)
	}
	return texts, cut, nil
}

// githubCategories son las categorías de origen de GitHub que corresponden a una de las de jighub.
var githubCategories = map[string]string{"announcements": "anuncios", "q-a": "preguntas", "show-and-tell": "mostrar", "polls": community.PollCategorySlug}

const originSuffix = " (GitHub)"

// matchCategory busca en el proyecto la categoría del origen: por dirección o por nombre. Una con respuesta marcada solo vale
// si la del proyecto también la admite.
func matchCategory(have []store.DiscussionCategory, c DiscussionCategory, suffix string) (uuid.UUID, bool) {
	name := plainLine(c.Name, community.MaxCategoryName)
	suffixed := plainLine(c.Name, community.MaxCategoryName-utf8.RuneCountInString(suffix)) + suffix
	alias := githubCategories[c.Slug]
	for _, h := range have {
		if c.Answerable && h.Kind != community.CatQuestion {
			continue
		}
		if h.Slug == c.Slug || h.Slug == alias || strings.EqualFold(h.Name, name) || strings.EqualFold(h.Name, suffixed) {
			return h.ID, true
		}
	}
	return uuid.Nil, false
}

// discussionCategory devuelve la categoría donde entra, creándola si falta. note dice que no cupo en la suya. Se llama con el
// candado de numeración tomado, el mismo que serializa los cambios de categorías.
func (r *runner) discussionCategory(ctx context.Context, q *store.Queries, c DiscussionCategory) (id uuid.UUID, note string, err error) {
	have, err := q.ListDiscussionCategories(ctx, r.proj.ID)
	if err != nil {
		return uuid.Nil, "", err
	}
	if len(have) == 0 { // las de por defecto primero: con una sola ya no se sembrarían
		for _, def := range community.DefaultCategories {
			def.ProjectID = r.proj.ID
			if _, err := q.CreateDiscussionCategory(ctx, def); err != nil {
				return uuid.Nil, "", err
			}
		}
		if have, err = q.ListDiscussionCategories(ctx, r.proj.ID); err != nil {
			return uuid.Nil, "", err
		}
	}
	suffix := originSuffix
	if r.m.Provider == ProviderFile {
		suffix = " (traída)" // idioma: no (contenido que se guarda en la discusión)
	}
	if id, ok := matchCategory(have, c, suffix); ok {
		return id, "", nil
	}
	taken := func(name, slug string) (bool, bool) {
		var byName, bySlug bool
		for _, h := range have {
			byName = byName || strings.EqualFold(h.Name, name)
			bySlug = bySlug || h.Slug == slug
		}
		return byName, bySlug
	}
	name := plainLine(c.Name, community.MaxCategoryName)
	if name == "" {
		name = r.label()
	}
	if used, _ := taken(name, ""); used {
		name = plainLine(c.Name, community.MaxCategoryName-utf8.RuneCountInString(suffix)) + suffix
	}
	usedName, _ := taken(name, "")
	if len(have) >= community.MaxCategories || usedName {
		i := max(0, slices.IndexFunc(have, func(h store.DiscussionCategory) bool { return h.Slug == "general" }))
		return have[i].ID, "Entró en la categoría «" + have[i].Name + "»: no cabía la de origen («" + name + "»).", nil // idioma: no (contenido que se guarda en la discusión)
	}
	base := community.CategorySlug(c.Slug)
	if base == "" {
		base = "github"
	}
	slug := base
	for i := 2; ; i++ {
		if _, used := taken("", slug); !used {
			break
		}
		slug = strings.TrimRight(clip(base, 34), "-") + "-" + strconv.Itoa(i)
	}
	kind := community.CatGeneral
	switch {
	case c.Kind == community.CatAnnouncement || c.Kind == community.CatPoll:
		kind = c.Kind
	case c.Answerable:
		kind = community.CatQuestion
	case c.Slug == "announcements":
		kind = community.CatAnnouncement
	}
	var position int32
	for _, h := range have {
		position = max(position, h.Position+1)
	}
	made, err := q.InsertDiscussionCategory(ctx, store.InsertDiscussionCategoryParams{ProjectID: r.proj.ID, Slug: slug, Name: name,
		Description: plainLine(c.Description, community.MaxCategoryHelp), Kind: kind, Position: position})
	if err != nil {
		return uuid.Nil, "", err
	}
	return made.ID, "", nil
}

type discussionResult struct {
	number  int // en jighub; 0 si ya no está
	created bool
	added   int    // comentarios nuevos
	note    string // algo que decir de dónde entró
}

// writeDiscussion guarda una discusión y lo nuevo de su conversación en una transacción. Una que ya está no se toca (aquí pudo
// cambiarse): solo recibe los comentarios que faltan.
func (r *runner) writeDiscussion(ctx context.Context, d Discussion, t DiscussionThread, origin, body string, texts []string) (discussionResult, error) {
	source, number := r.m.Source, int32(d.Number)
	author := r.person(plainLine(d.Author, 100))
	var res discussionResult
	err := r.s.inTx(ctx, func(q *store.Queries) error {
		res = discussionResult{}
		// Lo apagado o lo que cambió de visibilidad mientras corría la migración también cuenta.
		p, err := q.GetProjectByID(ctx, r.proj.ID)
		if err != nil {
			return err
		}
		if !p.DiscussionsOn || p.DiscussionsReadOnly {
			return errDiscussionsOff
		}
		if wouldExpose(p.Visibility, origin) {
			return errDiscussionsSeen
		}
		if err := q.LockDiscussionNumbers(ctx, r.proj.ID.String()); err != nil {
			return err
		}
		known, err := q.GetDiscussionImport(ctx, store.GetDiscussionImportParams{ProjectID: r.proj.ID, Source: source, SourceNumber: number})
		var local int32
		switch {
		case err == nil:
			if known.DiscussionID == nil || known.Number == nil {
				return nil // ya no está aquí: no se resucita
			}
			local = *known.Number
		case isNoRows(err):
			category, note, err := r.discussionCategory(ctx, q, d.Category)
			if err != nil {
				return err
			}
			local, err = q.NextDiscussionNumber(ctx, r.proj.ID)
			if err != nil {
				return err
			}
			if local > maxDiscussions {
				return overLimit("un proyecto admite hasta %d discusiones al migrar", maxDiscussions) // idioma: no (informe de la migración)
			}
			state := "abierta"
			if d.Closed {
				state = "cerrada"
			}
			row, err := q.InsertImportedDiscussion(ctx, store.InsertImportedDiscussionParams{ProjectID: r.proj.ID, Number: local, CategoryID: category,
				Title: discussionTitle(d), AuthorName: author, State: state, Locked: d.Locked, CreatedAt: tstz(d.CreatedAt), LastActivityAt: tstz(d.CreatedAt)})
			if err != nil {
				return err
			}
			desc, err := q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: r.proj.ID, SubjectKind: "discussion", SubjectKey: strconv.Itoa(int(local))})
			if err != nil {
				return err
			}
			if err := q.SetImportedDescription(ctx, store.SetImportedDescriptionParams{ID: desc.ID, Body: body, AuthorName: author, CreatedAt: tstz(d.CreatedAt)}); err != nil {
				return err
			}
			if err := q.InsertDiscussionImport(ctx, store.InsertDiscussionImportParams{ProjectID: r.proj.ID, Source: source, SourceNumber: number,
				DiscussionID: &row.ID, CreatedMigration: r.m.ID, MigrationID: r.m.ID, ImportedBy: r.by}); err != nil {
				return err
			}
			res.created, res.note = true, note
		default:
			return err
		}
		rows, err := q.ListDiscussionImportComments(ctx, store.ListDiscussionImportCommentsParams{ProjectID: r.proj.ID, Source: source, SourceNumber: number})
		if err != nil {
			return err
		}
		res.number = int(local)
		have := map[string]*uuid.UUID{} // los ya traídos; nil si aquí se eliminó
		for _, row := range rows {
			have[row.SourceCommentID] = row.CommentID
		}
		var latest time.Time
		for i, c := range t.Comments {
			if _, ok := have[c.ID]; ok || c.ID == "" || strings.TrimSpace(c.Body) == "" {
				continue
			}
			var thread *uuid.UUID
			text := texts[i]
			if c.ReplyTo != "" {
				if thread = have[c.ReplyTo]; thread == nil {
					text = issues.TrimBody("*Contestaba a un comentario que no está aquí.*\n\n" + text) // idioma: no (contenido que se guarda en la discusión)
				}
			}
			id, err := q.InsertImportedReply(ctx, store.InsertImportedReplyParams{ProjectID: r.proj.ID, SubjectKey: strconv.Itoa(int(local)), ThreadID: thread,
				AuthorName: r.person(plainLine(c.Author, 100)), Body: text, CreatedAt: tstz(c.CreatedAt)})
			if err != nil {
				return err
			}
			have[c.ID] = &id
			if err := q.InsertDiscussionImportComment(ctx, store.InsertDiscussionImportCommentParams{ProjectID: r.proj.ID, Source: source, SourceNumber: number,
				SourceCommentID: c.ID, CommentID: &id}); err != nil {
				return err
			}
			if c.Answer {
				if err := q.SetImportedDiscussionAnswer(ctx, store.SetImportedDiscussionAnswerParams{ProjectID: r.proj.ID, Number: local, AnswerCommentID: &id}); err != nil {
					return err
				}
			}
			if c.CreatedAt.After(latest) {
				latest = c.CreatedAt
			}
			res.added++
		}
		if !latest.IsZero() {
			if err := q.SetImportedDiscussionActivity(ctx, store.SetImportedDiscussionActivityParams{ProjectID: r.proj.ID, Number: local, LastActivityAt: tstz(latest)}); err != nil {
				return err
			}
		}
		return q.FinishDiscussionImport(ctx, store.FinishDiscussionImportParams{ProjectID: r.proj.ID, Source: source, SourceNumber: number,
			MigrationID: r.m.ID, Comments: int32(res.added), Omitted: int32(t.Hidden), ImportedBy: r.by})
	})
	return res, err
}

// discussionsDenied deja la pieza hecha diciendo que el origen no dejó leerlas; cualquier otro fallo sigue su camino.
func (r *runner) discussionsDenied(ctx context.Context, pr *progress, err error) error {
	var pe *PermanentError
	if !errors.As(err, &pe) {
		return err
	}
	msg := "No se trajeron todas las discusiones: " + r.label() + " no dejó leerlas. " + oneLine(pe.Msg) // idioma: no (informe de la migración)
	r.addNote(ctx, PieceDiscussions, "", msg, "", "")
	pr.detail = msg
	return nil
}

func (r *runner) discussionsPiece(ctx context.Context, pr *progress) error {
	src, ok := r.prov.(DiscussionSource)
	if !ok {
		pr.detail = "Este origen no tiene discusiones que traer" // idioma: no (informe de la migración)
		return nil
	}
	proj, err := r.s.Q.GetProjectByID(ctx, r.proj.ID)
	if err != nil {
		return err
	}
	if !proj.DiscussionsOn || proj.DiscussionsReadOnly {
		pr.detail = discussionsOffText
		return nil
	}
	if !src.Authenticated() { // sin token la pieza se omite y lo dice (skipWithoutToken)
		return &PermanentError{Code: CodeAuth, Msg: r.label() + " solo entrega las discusiones con un token."} // idioma: no (informe de la migración)
	}
	origin, err := src.Visibility(ctx)
	if err != nil {
		return r.discussionsDenied(ctx, pr, err)
	}
	if wouldExpose(proj.Visibility, origin) {
		pr.detail = discussionsSeenText
		return nil
	}
	comments, hidden := 0, 0
	// El resumen se rehace con cada discusión, para que un tope a mitad no lo deje sin decir.
	say := func() {
		parts := []string{fmt.Sprintf("Con %d %s", comments, pluralWord(comments, "comentario o respuesta", "comentarios y respuestas"))} // idioma: no (informe de la migración)
		if hidden > 0 {
			parts = append(parts, fmt.Sprintf("%s fuera %d %s en %s", pluralWord(hidden, "quedó", "quedaron"), hidden, pluralWord(hidden, "oculto o borrado", "ocultos o borrados"), r.label())) // idioma: no (informe de la migración)
		}
		parts = append(parts, "los votos, las reacciones y cuáles estaban fijadas no se traen") // idioma: no (informe de la migración)
		pr.detail = strings.Join(parts, "; ")
	}
	listed := 0
	enabled, err := src.Discussions(ctx, func(d Discussion, total int) error {
		listed++
		pr.total = max(total, listed)
		known, err := r.s.Q.GetDiscussionImport(ctx, store.GetDiscussionImportParams{ProjectID: r.proj.ID, Source: r.m.Source, SourceNumber: int32(d.Number)})
		if err != nil && !isNoRows(err) {
			return err
		}
		if err == nil {
			// Ya hecha por esta misma migración (tras una espera o un reinicio): se cuenta sin volver a pedirla.
			if known.MigrationID == r.m.ID {
				if known.Number != nil { // una interrupción pudo dejar sus archivos sin copiar
					r.discussionAssets(ctx, d, int(*known.Number))
				}
				if known.CreatedMigration == r.m.ID {
					pr.created++
				} else {
					pr.existing++
				}
				comments, hidden = comments+int(known.Comments), hidden+int(known.Omitted)
				say()
				return pr.tick(ctx)
			}
			if known.DiscussionID == nil {
				pr.existing++
				return pr.tick(ctx)
			}
		}
		if comments >= maxDiscussionComments {
			return overLimit("una migración trae como mucho %d comentarios de discusiones (vuelve a migrar para seguir)", maxDiscussionComments) // idioma: no (informe de la migración)
		}
		ref := "#" + itoa(d.Number)
		res, omitted, cut, err := r.bringDiscussion(ctx, src, d, origin)
		if err != nil {
			var we *WaitError
			var pe *PermanentError
			if errors.As(err, &we) || errors.As(err, &pe) || errors.As(err, new(*tope.MemoryError)) || errors.Is(err, issueimport.ErrLimit) ||
				errors.Is(err, errDiscussionsOff) || errors.Is(err, errDiscussionsSeen) || ctx.Err() != nil {
				return err
			}
			pr.failed++
			r.addNote(ctx, PieceDiscussions, ref, "No se pudo traer: "+oneLine(issueimport.Reason(err)), "", originLink(d.URL)) // idioma: no (informe de la migración)
			return pr.tick(ctx)
		}
		if res.created {
			pr.created++
		} else {
			pr.existing++
		}
		comments, hidden = comments+res.added, hidden+omitted
		var out []string
		if res.note != "" {
			out = append(out, res.note)
		}
		if omitted > 0 {
			out = append(out, fmt.Sprintf("Quedaron fuera %d comentarios ocultos o borrados en %s.", omitted, r.label())) // idioma: no (informe de la migración)
		}
		out = append(out, cut...)
		if len(out) > 0 {
			r.addNote(ctx, PieceDiscussions, ref, strings.Join(out, " "), "", originLink(d.URL))
		}
		say()
		return pr.tick(ctx)
	})
	switch {
	case errors.Is(err, errDiscussionsOff):
		pr.detail = discussionsOffText
		return nil
	case errors.Is(err, errDiscussionsSeen):
		pr.detail = discussionsSeenText
		return nil
	case err != nil:
		return r.discussionsDenied(ctx, pr, err)
	case !enabled:
		pr.detail = "El repositorio no tiene las discusiones encendidas" // idioma: no (informe de la migración)
	case listed == 0:
		pr.detail = "El repositorio no tiene discusiones" // idioma: no (informe de la migración)
	}
	return nil
}

// bringDiscussion lee la conversación, arma los textos y guarda. omitted son los ocultos o borrados; cut, lo que se recortó.
func (r *runner) bringDiscussion(ctx context.Context, src DiscussionSource, d Discussion, origin string) (res discussionResult, omitted int, cut []string, err error) {
	var t DiscussionThread
	if d.Comments > 0 {
		if t, err = src.Thread(ctx, d); err != nil {
			return res, 0, nil, err
		}
	}
	body, cutBody, err := r.discussionBody(ctx, d)
	if err != nil {
		return res, 0, nil, err
	}
	texts, cutComments, err := r.discussionTexts(t.Comments)
	if err != nil {
		return res, 0, nil, err
	}
	res, err = r.writeDiscussion(ctx, d, t, origin, body, texts)
	if err == nil && res.number > 0 {
		r.discussionAssets(ctx, d, res.number)
	}
	if cutBody {
		cut = append(cut, "El texto de la discusión se recortó.") // idioma: no (informe de la migración)
	}
	if cutComments > 0 {
		cut = append(cut, fmt.Sprintf("Se recortaron comentarios demasiado largos: %d.", cutComments)) // idioma: no (informe de la migración)
	}
	if t.Cut {
		cut = append(cut, fmt.Sprintf("Quedó fuera parte de la conversación: se trajeron los primeros %d comentarios.", len(t.Comments))) // idioma: no (informe de la migración)
	}
	return res, t.Hidden, cut, err
}
