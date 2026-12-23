package conv

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/md"
	"jighub/internal/store"
)

// ErrBadLink se devuelve cuando el destino de un enlace no existe o no se entiende.
var ErrBadLink = errors.New("no encontré ese destino: escribe @12, #7 o proyecto@3")

// Link es un enlace propio de jighub entre dos sujetos, visto desde uno de ellos.
type Link struct {
	ID       int64
	Rel      string // relates | fixes | follows
	Incoming bool   // otro sujeto apunta a este
	Label    string // «@12», «#7», «acuario@3»
	Href     string
	Title    string
	Kind     string // «cambio», «issue»
}

// AddLink enlaza el sujeto con el destino escrito como @12, #7 o proyecto@3. Es idempotente.
func (s *Service) AddLink(ctx context.Context, sub Subject, actor Actor, rel, target string) error {
	if err := s.subjectOK(sub); err != nil {
		return err
	}
	if rel != "relates" && rel != "fixes" && rel != "follows" {
		return ErrBadLink
	}
	var tok *md.Token
	toks, err := md.Tokens(ctx, []byte(target))
	if err != nil {
		return err
	}
	for _, t := range toks {
		if t.Kind == md.TokLand || t.Kind == md.TokItem {
			t := t
			tok = &t
			break
		}
	}
	if tok == nil {
		return ErrBadLink
	}
	kind := "land"
	if tok.Kind == md.TokItem {
		kind = "issue"
	}
	if tok.Org != "" && tok.Org != sub.Project.OrgSlug {
		mine, err := antes.OrgSlugs(ctx, s.q, sub.Project.OrgID, sub.Project.OrgSlug)
		if err != nil {
			return err
		}
		if !slices.Contains(mine, tok.Org) {
			return ErrBadLink // no hay enlaces entre organizaciones
		}
	}
	tp := sub.Project.ID
	if tok.Project != "" {
		p, err := antes.Project(ctx, s.q, sub.Project.OrgID, tok.Project)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBadLink
		} else if err != nil {
			return err
		}
		tp = p.ID
	}
	if !CanRead(ctx, sub.Project.ID, tp) {
		return ErrBadLink // un proyecto que quien enlaza no puede leer es como uno que no existe
	}
	key := strconv.FormatUint(tok.Num, 10)
	if tp == sub.Project.ID && kind == sub.Kind && key == sub.Key {
		return ErrBadLink
	}
	k, ok := s.KindOf(kind)
	if !ok {
		return ErrBadLink
	}
	if k.Exists != nil {
		if ex, err := k.Exists(ctx, s.q, tp, key); err != nil {
			return err
		} else if !ex {
			return ErrBadLink
		}
	}
	n, err := s.q.InsertLink(ctx, store.InsertLinkParams{
		ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, Rel: rel, TargetProjectID: tp, TargetKind: kind, TargetKey: key, CreatedBy: actor.Name,
	})
	if err != nil || n == 0 {
		return err
	}
	return s.RecordEvent(ctx, sub, actor, "linked", map[string]any{"rel": rel, "target": tok.Raw})
}

// RemoveLink quita un enlace propio de este sujeto.
func (s *Service) RemoveLink(ctx context.Context, sub Subject, actor Actor, id int64) error {
	l, err := s.q.GetLink(ctx, id)
	if err != nil || l.ProjectID != sub.Project.ID || l.SubjectKind != sub.Kind || l.SubjectKey != sub.Key {
		return ErrNotFound
	}
	if n, err := s.q.DeleteLink(ctx, store.DeleteLinkParams{ID: id, ProjectID: sub.Project.ID}); err != nil || n == 0 {
		return err
	}
	return s.RecordEvent(ctx, sub, actor, "unlinked", map[string]any{"rel": l.Rel})
}

// Links devuelve los enlaces propios del sujeto: los que salen de él y los que llegan.
func (s *Service) Links(ctx context.Context, sub Subject) ([]Link, error) {
	out, err := s.q.ListLinksFrom(ctx, store.ListLinksFromParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return nil, err
	}
	in, err := s.q.ListLinksTo(ctx, store.ListLinksToParams{TargetProjectID: sub.Project.ID, TargetKind: sub.Kind, TargetKey: sub.Key})
	if err != nil {
		return nil, err
	}
	var res []Link
	for _, l := range out {
		k, ok := s.KindOf(l.TargetKind)
		if !ok || !CanRead(ctx, sub.Project.ID, l.TargetProjectID) {
			continue
		}
		x := Link{ID: l.ID, Rel: l.Rel, Label: k.Ref(l.TargetKey), Href: "/" + sub.Project.OrgSlug + "/" + l.TargetSlug + k.Path(l.TargetKey), Kind: k.Label}
		if l.TargetProjectID != sub.Project.ID {
			x.Label = l.TargetSlug + x.Label
		}
		if k.Title != nil {
			x.Title = k.Title(ctx, s.q, l.TargetProjectID, l.TargetKey)
		}
		res = append(res, x)
	}
	for _, l := range in {
		k, ok := s.KindOf(l.SubjectKind)
		if !ok || !CanRead(ctx, sub.Project.ID, l.ProjectID) {
			continue
		}
		x := Link{ID: l.ID, Rel: l.Rel, Incoming: true, Label: k.Ref(l.SubjectKey), Href: "/" + sub.Project.OrgSlug + "/" + l.SourceSlug + k.Path(l.SubjectKey), Kind: k.Label}
		if l.ProjectID != sub.Project.ID {
			x.Label = l.SourceSlug + x.Label
		}
		if k.Title != nil {
			x.Title = k.Title(ctx, s.q, l.ProjectID, l.SubjectKey)
		}
		res = append(res, x)
	}
	return res, nil
}
