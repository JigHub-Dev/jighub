package conv

// Lectura paginada. Ninguna petición trae una conversación entera: se eligen las filas sin leer sus textos (conv_pagina.sql) y
// después se leen solo las elegidas, que arma la misma función que Load. Hay tres formas de elegir: la página web (principio,
// final y el tramo que se pida), los hilos por línea del diff, y las listas de la API, con tope de bytes.

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	pageHead = 10 // entradas del principio de la línea de tiempo que salen siempre
	pageSpan = 20 // las del tramo pedido
	pageTail = 20 // las del final

	replyHead = 2  // primeras respuestas de cada hilo
	replyTail = 5  // últimas
	replySpan = 30 // las del tramo pedido de un hilo

	linePage  = 50 // hilos por línea de cada petición del diff
	lineTail  = 10 // últimas respuestas de cada uno
	afterPost = 20 // últimas respuestas al repintar un hilo

	listReplies = 20      // respuestas de cada hilo en una lista de la API
	planBytes   = 2 << 20 // texto que lee como mucho una petición de la API, salvo que un solo hilo o comentario pese más
)

// ErrBadCursor: se pidió seguir desde algo que no está en esta conversación.
var ErrBadCursor = idioma.NuevoError(textos.IssuesDConvCursor)

// PageRequest es la parte de la conversación que pide quien mira una página.
type PageRequest struct {
	After   int64       // puesto de la línea de tiempo tras el que empieza el tramo del medio; 0: solo principio y final
	Comment *uuid.UUID  // comentario que tiene que salir (el de un enlace #c-…)
	Thread  *uuid.UUID  // hilo cuyas respuestas se siguen leyendo
	Replies int64       // puesto de la respuesta de Thread tras la que seguir
	Keep    []uuid.UUID // hilos que salen siempre (la respuesta marcada de una discusión)
}

// More marca en la línea de tiempo un tramo sin cargar: se lee pidiendo After.
type More struct{ After int64 }

// ReplyGap marca respuestas sin cargar antes de Thread.Replies[Before]: se leen pidiendo After.
type ReplyGap struct {
	Before int
	After  int64
}

// Plan es lo que va a leer una petición de la API, ya elegido y sin leer: Bytes y Rows dicen cuánto apartar antes.
type Plan struct {
	Bytes, Rows int64
	Next        string // para pedir lo que sigue; «» si no hay más

	roots   []uuid.UUID
	replies []store.PageReplyIDsRow
	only    map[uuid.UUID]bool // en una lista de comentarios sueltos, cuáles salen
	extra   []uuid.UUID        // en una lista de comentarios sueltos, las respuestas
}

// FlatComment es un comentario de una lista sin hilos.
type FlatComment struct {
	Comment Comment
	Reply   bool
}

// replyWindow es qué respuestas de cada hilo se leen.
type replyWindow struct {
	head, tail, skip, span int64
	focus                  uuid.UUID
}

func (s *Service) pickReplies(ctx context.Context, v Viewer, roots []uuid.UUID, w replyWindow) ([]store.PageReplyIDsRow, error) {
	if len(roots) == 0 {
		return nil, nil
	}
	return s.q.PageReplyIDs(ctx, store.PageReplyIDsParams{Threads: roots, Moderator: v.Moderator, Viewer: v.UserID,
		Head: w.head, Tail: w.tail, Focus: w.focus, Skip: w.skip, Span: w.span})
}

// picked es lo elegido de una conversación.
type picked struct {
	comments     []uuid.UUID
	events, refs []int64
	description  bool
}

// descriptionID es el identificador de la descripción de sub, si tiene.
func (s *Service) descriptionID(ctx context.Context, sub Subject) ([]uuid.UUID, error) {
	desc, err := s.q.GetDescription(ctx, store.GetDescriptionParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return []uuid.UUID{desc.ID}, nil
}

// readPicked lee lo elegido y lo arma como Load.
func (s *Service) readPicked(ctx context.Context, sub Subject, v Viewer, p picked) (Conversation, error) {
	var d convData
	pid, kind, key := sub.Project.ID, sub.Kind, sub.Key
	if p.description {
		desc, err := s.descriptionID(ctx, sub)
		if err != nil {
			return Conversation{}, err
		}
		p.comments = append(p.comments, desc...)
	}
	var reads []func(context.Context) error
	if len(p.comments) > 0 {
		reads = append(reads, func(ctx context.Context) (err error) {
			d.rows, err = s.q.PageComments(ctx, store.PageCommentsParams{ProjectID: pid, SubjectKind: kind, SubjectKey: key, Ids: p.comments, Viewer: v.UserID})
			return err
		}, func(ctx context.Context) error {
			reacts, err := s.q.PageReactions(ctx, p.comments)
			for _, r := range reacts {
				d.reacts = append(d.reacts, store.ListReactionsRow(r))
			}
			return err
		})
	}
	if len(p.events) > 0 {
		reads = append(reads, func(ctx context.Context) (err error) {
			d.events, err = s.q.PageEvents(ctx, store.PageEventsParams{ProjectID: pid, SubjectKind: kind, SubjectKey: key, Ids: p.events})
			return err
		})
	}
	if len(p.refs) > 0 {
		reads = append(reads, func(ctx context.Context) error {
			refs, err := s.q.PageRefs(ctx, store.PageRefsParams{ProjectID: pid, SubjectKind: kind, SubjectKey: key, Ids: p.refs})
			for _, r := range refs {
				d.backs = append(d.backs, store.ListRefsToRow(r))
			}
			return err
		})
	}
	reads = append(reads, func(ctx context.Context) (err error) {
		d.mods, err = s.q.PageModeration(ctx, store.PageModerationParams{ProjectID: pid, SubjectKind: kind, SubjectKey: key, Ids: p.comments})
		return err
	})
	if err := db.Juntas(ctx, reads...); err != nil {
		return Conversation{}, err
	}
	return s.assemble(ctx, sub, v, d), nil
}

// markGaps anota en un hilo las respuestas que no se cargaron. reps son las elegidas de ese hilo, en orden.
func markGaps(t *Thread, reps []store.PageReplyIDsRow) {
	if len(reps) == 0 {
		return
	}
	t.Omitted = int(reps[0].Total) - len(reps)
	var prev int64
	for _, r := range reps {
		if r.Pos > prev+1 {
			at := r.At.Time
			before := slices.IndexFunc(t.Replies, func(c Comment) bool { return !c.CreatedAt.Before(at) })
			if before < 0 {
				before = len(t.Replies)
			}
			t.Gaps = append(t.Gaps, ReplyGap{Before: before, After: prev})
		}
		prev = r.Pos
	}
}

func byThread(reps []store.PageReplyIDsRow) map[uuid.UUID][]store.PageReplyIDsRow {
	out := map[uuid.UUID][]store.PageReplyIDsRow{}
	for _, r := range reps {
		out[r.ThreadID] = append(out[r.ThreadID], r)
	}
	return out
}

// threadsIn son los hilos roots de cv, en ese orden; los que no se pueden enseñar faltan.
func threadsIn(cv Conversation, roots []uuid.UUID, reps []store.PageReplyIDsRow) []Thread {
	found := map[uuid.UUID]*Thread{}
	for _, e := range cv.Entries {
		if e.Thread != nil {
			found[e.Thread.Root.ID] = e.Thread
		}
	}
	for i := range cv.Lines {
		if _, ok := found[cv.Lines[i].Root.ID]; !ok {
			found[cv.Lines[i].Root.ID] = &cv.Lines[i]
		}
	}
	of := byThread(reps)
	out := make([]Thread, 0, len(roots))
	for _, id := range roots {
		if t := found[id]; t != nil {
			markGaps(t, of[id])
			out = append(out, *t)
		}
	}
	return out
}

func (s *Service) readThreads(ctx context.Context, sub Subject, v Viewer, roots []uuid.UUID, reps []store.PageReplyIDsRow) ([]Thread, error) {
	if len(roots) == 0 {
		return nil, nil
	}
	ids := slices.Clone(roots)
	for _, r := range reps {
		ids = append(ids, r.ID)
	}
	cv, err := s.readPicked(ctx, sub, v, picked{comments: ids})
	if err != nil {
		return nil, err
	}
	return threadsIn(cv, roots, reps), nil
}

// own dice si un comentario es de la conversación de sub.
func own(c store.ConvComment, sub Subject) bool {
	return c.ProjectID == sub.Project.ID && c.SubjectKind == sub.Kind && c.SubjectKey == sub.Key && c.Role == "comment"
}

// LoadPage arma la parte de la conversación que pinta una página: descripción, contadores de la conversación entera y, de la
// línea de tiempo, el principio, el final y el tramo que pida req, con un More donde falta algo. Lines va vacío (LinePage).
func (s *Service) LoadPage(ctx context.Context, sub Subject, v Viewer, req PageRequest) (Conversation, error) {
	if err := s.subjectOK(sub); err != nil {
		return Conversation{}, err
	}
	// Lo que citan proyectos que quien mira no lee no cuenta: ni hueco, ni puesto, ni «hay más».
	wide, sources, err := s.readableSources(ctx, sub)
	if err != nil {
		return Conversation{}, err
	}
	skip, span := position(req.After), int64(0)
	if skip > 0 {
		span = pageSpan
	}
	replies := replyWindow{head: replyHead, tail: replyTail}
	target := req.Comment
	if req.Thread != nil {
		target = req.Thread
	}
	if target != nil {
		c, err := s.q.GetComment(ctx, *target)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Conversation{}, err
		}
		if err == nil && own(c, sub) && c.PendingBy == nil {
			root := c
			if c.ThreadID != nil {
				if root, err = s.q.GetComment(ctx, *c.ThreadID); err != nil {
					return Conversation{}, err
				}
				before, err := s.q.PageRepliesBefore(ctx, store.PageRepliesBeforeParams{Thread: root.ID, Moderator: v.Moderator, Viewer: v.UserID, At: c.CreatedAt, ID: c.ID})
				if err != nil {
					return Conversation{}, err
				}
				replies.focus, replies.skip, replies.span = root.ID, max(before-replySpan/2, 0), replySpan
			}
			if req.Thread != nil {
				replies.focus, replies.skip, replies.span = root.ID, position(req.Replies), replySpan
			}
			if skip == 0 { // su hilo, aunque quede en medio
				before, err := s.q.PageEntriesBefore(wide, store.PageEntriesBeforeParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key,
					Moderator: v.Moderator, Viewer: v.UserID, At: root.CreatedAt, ID: root.ID, Sources: sources})
				if err != nil {
					return Conversation{}, err
				}
				skip, span = before, 1
			}
		}
	}
	keep := req.Keep
	if keep == nil {
		keep = []uuid.UUID{}
	}
	// conLoCitado da a una lectura de Juntas el alcance ancho de wide.
	conLoCitado := func(ctx context.Context) context.Context { return seeing(ctx, rls.From(wide).Orgs()...) }
	var line []store.PageTimelineRow
	var n store.PageCountsRow
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) {
			line, err = s.q.PageTimeline(conLoCitado(ctx), store.PageTimelineParams{Keep: keep, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key,
				Moderator: v.Moderator, Viewer: v.UserID, Head: pageHead, Tail: pageTail, Skip: skip, Span: span, Sources: sources})
			return err
		},
		func(ctx context.Context) (err error) {
			n, err = s.q.PageCounts(ctx, store.PageCountsParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, Viewer: v.UserID})
			return err
		},
	); err != nil {
		return Conversation{}, err
	}
	var p picked
	var roots []uuid.UUID
	for _, r := range line {
		switch r.Src {
		case 0:
			roots = append(roots, r.CommentID)
		case 1:
			p.events = append(p.events, r.Seq)
		default:
			p.refs = append(p.refs, r.Seq)
		}
	}
	var reps []store.PageReplyIDsRow
	var desc []uuid.UUID
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { reps, err = s.pickReplies(ctx, v, roots, replies); return err },
		func(ctx context.Context) (err error) { desc, err = s.descriptionID(conLoCitado(ctx), sub); return err },
	); err != nil {
		return Conversation{}, err
	}
	p.comments = slices.Clone(roots)
	for _, r := range reps {
		p.comments = append(p.comments, r.ID)
	}
	p.comments = append(p.comments, desc...)
	cv, err := s.readPicked(wide, sub, v, p)
	if err != nil {
		return Conversation{}, err
	}
	of := byThread(reps)
	for _, e := range cv.Entries {
		if e.Thread != nil {
			markGaps(e.Thread, of[e.Thread.Root.ID])
		}
	}
	cv.Entries = withMore(cv.Entries, line)
	cv.Count, cv.OpenLines, cv.Pending, cv.Lines = int(n.Live), int(n.OpenLines), int(n.Pending), nil
	return cv, nil
}

// withMore mete un More donde line salta de puesto.
func withMore(entries []Entry, line []store.PageTimelineRow) []Entry {
	type gap struct {
		since time.Time
		after int64
	}
	var gaps []gap
	var prev int64
	var since time.Time
	for _, r := range line {
		if r.Pos > prev+1 {
			gaps = append(gaps, gap{since, prev})
		}
		prev, since = r.Pos, r.At.Time
	}
	if len(gaps) == 0 {
		return entries
	}
	out := make([]Entry, 0, len(entries)+len(gaps))
	for _, e := range entries {
		for len(gaps) > 0 && e.At.After(gaps[0].since) {
			out = append(out, Entry{At: gaps[0].since, More: &More{After: gaps[0].after}})
			gaps = gaps[1:]
		}
		out = append(out, e)
	}
	for _, g := range gaps {
		out = append(out, Entry{At: g.since, More: &More{After: g.after}})
	}
	return out
}

// LoadThread es el hilo root tal como se repinta tras escribir en él (principio y final de sus respuestas); nil si no se puede
// enseñar o no es de sub. Con un pendiente, solo a su autor.
func (s *Service) LoadThread(ctx context.Context, sub Subject, v Viewer, root uuid.UUID) (*Thread, error) {
	if err := s.subjectOK(sub); err != nil {
		return nil, err
	}
	reps, err := s.pickReplies(ctx, v, []uuid.UUID{root}, replyWindow{head: replyHead, tail: afterPost})
	if err != nil {
		return nil, err
	}
	// PageReplyIDs no filtra por sujeto: si la raíz no es de sub, PageComments no la trae y sus respuestas tampoco.
	ts, err := s.readThreads(ctx, sub, v, []uuid.UUID{root}, reps)
	if err != nil || len(ts) == 0 {
		return nil, err
	}
	return &ts[0], nil
}

// LinePage son los hilos por línea anteriores a before (nil: los más nuevos), del más antiguo al más nuevo; next dice desde
// dónde seguir hacia atrás (nil: no hay más) y pending cuántos comentarios sin enviar tiene quien mira.
func (s *Service) LinePage(ctx context.Context, sub Subject, v Viewer, before *uuid.UUID) (threads []Thread, next *uuid.UUID, pending int, err error) {
	if err := s.subjectOK(sub); err != nil {
		return nil, nil, 0, err
	}
	if err := s.cursorIn(ctx, sub, before); err != nil {
		return nil, nil, 0, err
	}
	roots, err := s.q.PageLineRoots(ctx, store.PageLineRootsParams{Before: before, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key,
		Viewer: v.UserID, Moderator: v.Moderator, N: linePage + 1})
	if err != nil {
		return nil, nil, 0, err
	}
	if len(roots) > linePage {
		roots = roots[:linePage]
		last := roots[linePage-1] // copia: roots se invierte después
		next = &last
	}
	slices.Reverse(roots)
	reps, err := s.pickReplies(ctx, v, roots, replyWindow{head: replyHead, tail: lineTail})
	if err != nil {
		return nil, nil, 0, err
	}
	if threads, err = s.readThreads(ctx, sub, v, roots, reps); err != nil {
		return nil, nil, 0, err
	}
	n, err := s.q.PageCounts(ctx, store.PageCountsParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, Viewer: v.UserID})
	if err != nil {
		return nil, nil, 0, err
	}
	return threads, next, int(n.Pending), nil
}

// cursorIn comprueba que after sea un comentario de sub.
func (s *Service) cursorIn(ctx context.Context, sub Subject, after *uuid.UUID) error {
	if after == nil {
		return nil
	}
	c, err := s.q.GetComment(ctx, *after)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !own(c, sub) {
		return ErrBadCursor
	}
	return err
}

// position acota un puesto pedido en la dirección: sumado a un tramo no desborda, y ninguna lista llega ahí.
func position(n int64) int64 { return min(max(n, 0), 1<<40) }

// withReactions suma a las filas del plan las reacciones de lo que va a leer (ids y sus respuestas elegidas): también ocupan.
func (s *Service) withReactions(ctx context.Context, p Plan, ids []uuid.UUID) (Plan, error) {
	ids = slices.Clone(ids)
	for _, r := range p.replies {
		ids = append(ids, r.ID)
	}
	if len(ids) == 0 {
		return p, nil
	}
	n, err := s.q.PageReactionCount(ctx, ids)
	if err != nil {
		return Plan{}, err
	}
	p.Rows += n
	return p, nil
}

// PlanThreads elige los hilos que siguen a after: hasta limit, y menos si pesan más de planBytes.
func (s *Service) PlanThreads(ctx context.Context, sub Subject, after *uuid.UUID, limit int) (Plan, error) {
	if err := s.subjectOK(sub); err != nil {
		return Plan{}, err
	}
	if err := s.cursorIn(ctx, sub, after); err != nil {
		return Plan{}, err
	}
	rows, err := s.q.PageThreadRoots(ctx, store.PageThreadRootsParams{After: after, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, N: int32(limit) + 1})
	if err != nil {
		return Plan{}, err
	}
	roots := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		roots = append(roots, r.ID)
	}
	reps, err := s.pickReplies(ctx, Viewer{}, roots, replyWindow{head: listReplies})
	if err != nil {
		return Plan{}, err
	}
	of := byThread(reps)
	var p Plan
	for i, r := range rows {
		size, n := r.Bytes, int64(1)
		for _, x := range of[r.ID] {
			size, n = size+x.Bytes, n+1
		}
		if i == limit || i > 0 && p.Bytes+size > planBytes {
			p.Next = p.roots[len(p.roots)-1].String()
			break
		}
		p.Bytes, p.Rows = p.Bytes+size, p.Rows+n
		p.roots = append(p.roots, r.ID)
		p.replies = append(p.replies, of[r.ID]...)
	}
	return s.withReactions(ctx, p, p.roots)
}

// PlanReplies elige un hilo con las respuestas que siguen al puesto skip: hasta limit o listReplies, lo que sea menor.
func (s *Service) PlanReplies(ctx context.Context, sub Subject, root uuid.UUID, skip int64, limit int) (Plan, error) {
	if err := s.subjectOK(sub); err != nil {
		return Plan{}, err
	}
	c, err := s.q.GetComment(ctx, root)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (!own(c, sub) || c.ThreadID != nil || c.PendingBy != nil || c.DeletedAt.Valid) {
		return Plan{}, ErrNotFound
	}
	if err != nil {
		return Plan{}, err
	}
	span := int64(min(limit, listReplies))
	reps, err := s.pickReplies(ctx, Viewer{}, []uuid.UUID{root}, replyWindow{focus: root, skip: position(skip), span: span})
	if err != nil {
		return Plan{}, err
	}
	p := Plan{roots: []uuid.UUID{root}, replies: reps, Bytes: int64(len(c.Body) + len(c.AnchorCtx)), Rows: 1}
	for _, x := range reps {
		p.Bytes, p.Rows = p.Bytes+x.Bytes, p.Rows+1
	}
	if n := len(reps); n > 0 && reps[n-1].Pos < reps[n-1].Total {
		p.Next = strconv.FormatInt(reps[n-1].Pos, 10)
	}
	return s.withReactions(ctx, p, p.roots)
}

// PlanLatest elige el hilo root con sus últimas respuestas: lo que se contesta tras comentar.
func (s *Service) PlanLatest(ctx context.Context, sub Subject, root uuid.UUID) (Plan, error) {
	c, err := s.Comment(ctx, root)
	if err != nil {
		return Plan{}, err
	}
	reps, err := s.pickReplies(ctx, Viewer{}, []uuid.UUID{root}, replyWindow{tail: listReplies})
	if err != nil {
		return Plan{}, err
	}
	p := Plan{roots: []uuid.UUID{root}, replies: reps, Bytes: int64(len(c.Body) + len(c.AnchorCtx)), Rows: 1}
	for _, x := range reps {
		p.Bytes, p.Rows = p.Bytes+x.Bytes, p.Rows+1
	}
	return s.withReactions(ctx, p, p.roots)
}

// ReadThreads lee los hilos de un plan. Thread.Omitted dice cuántas respuestas quedan fuera.
func (s *Service) ReadThreads(ctx context.Context, sub Subject, v Viewer, p Plan) ([]Thread, error) {
	return s.readThreads(ctx, sub, v, p.roots, p.replies)
}

// PlanComments elige los comentarios sueltos que siguen a after, hilo tras hilo: hasta limit, y menos si pesan más de
// planBytes.
func (s *Service) PlanComments(ctx context.Context, sub Subject, after *uuid.UUID, limit int) (Plan, error) {
	if err := s.subjectOK(sub); err != nil {
		return Plan{}, err
	}
	if err := s.cursorIn(ctx, sub, after); err != nil {
		return Plan{}, err
	}
	rows, err := s.q.PageFlatComments(ctx, store.PageFlatCommentsParams{After: after, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, N: int32(limit) + 1})
	if err != nil {
		return Plan{}, err
	}
	p := Plan{only: map[uuid.UUID]bool{}}
	var last uuid.UUID
	seen := map[uuid.UUID]bool{}
	for i, r := range rows {
		if i == limit || i > 0 && p.Bytes+r.Bytes > planBytes {
			p.Next = last.String()
			break
		}
		last = r.ID
		p.only[r.ID] = true
		p.Bytes, p.Rows = p.Bytes+r.Bytes, p.Rows+1
		if !seen[r.Root] { // la raíz se lee también cuando la página empieza a mitad de su hilo
			seen[r.Root] = true
			p.roots = append(p.roots, r.Root)
		}
		if r.ID != r.Root {
			p.extra = append(p.extra, r.ID)
		}
	}
	return s.withReactions(ctx, p, append(slices.Clone(p.roots), p.extra...))
}

// ReadComments lee los comentarios de un plan de PlanComments.
func (s *Service) ReadComments(ctx context.Context, sub Subject, v Viewer, p Plan) ([]FlatComment, error) {
	if len(p.roots) == 0 {
		return nil, nil
	}
	cv, err := s.readPicked(ctx, sub, v, picked{comments: append(slices.Clone(p.roots), p.extra...)})
	if err != nil {
		return nil, err
	}
	var out []FlatComment
	for _, t := range threadsIn(cv, p.roots, nil) {
		if p.only[t.Root.ID] && !t.Root.Deleted {
			out = append(out, FlatComment{Comment: t.Root})
		}
		for _, r := range t.Replies {
			if p.only[r.ID] && !r.Deleted {
				out = append(out, FlatComment{Comment: r, Reply: true})
			}
		}
	}
	return out, nil
}
