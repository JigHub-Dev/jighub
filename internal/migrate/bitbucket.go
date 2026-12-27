package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"jighub/internal/issueimport"
)

// El origen Bitbucket Cloud: la API 2.0 con el cliente de internal/issueimport. Trae el código y los pull requests.
// Bitbucket no tiene etiquetas, hitos ni versiones, y su issue tracker y sus wikis se retiraron el 20 de agosto de 2026
// (PieceOffered): esas piezas no se ofrecen y, si alguien las pide, terminan sin nada. Cuesta una petición por página de la
// lista de pull requests y una por cada pull request (sus comentarios).

func init() {
	Register("bitbucket", func(repo, token, base string) (Provider, error) {
		r, err := issueimport.ParseBitbucket(repo)
		if err != nil {
			return nil, &PermanentError{Code: CodeInvalid, Msg: err.Error()}
		}
		bb := issueimport.NewBitbucket(token, r)
		if base != "" {
			bb.Base = base
		}
		return &Bitbucket{bb: bb}, nil
	})
}

// Bitbucket es el Provider de Bitbucket Cloud.
type Bitbucket struct{ bb *issueimport.Bitbucket }

var (
	_ Provider      = (*Bitbucket)(nil)
	_ IssueImporter = (*Bitbucket)(nil)
	_ RepoRefer     = (*Bitbucket)(nil)
)

// Oversized es cuántos elementos saltó el cliente por tamaño.
func (b *Bitbucket) Oversized() int { return b.bb.Oversized() }

func (b *Bitbucket) Name() string     { return "bitbucket" }
func (b *Bitbucket) Source() string   { return b.bb.Repo().Source() }
func (b *Bitbucket) Requests() int    { return b.bb.Requests() }
func (b *Bitbucket) CloneURL() string { return b.bb.Repo().URL() + ".git" }
func (b *Bitbucket) RepoRef() string  { return b.bb.Repo().Full() }

func (b *Bitbucket) Describe(ctx context.Context) (Repo, error) {
	in, err := b.bb.Repository(ctx)
	if err != nil {
		return Repo{}, wrap(err)
	}
	name := b.bb.Repo().Full()
	if in.FullName != "" {
		name = issueimport.Clip(in.FullName, 200)
	}
	return Repo{FullName: name, URL: b.bb.Repo().URL(), Private: in.Visibility() != "public"}, nil
}

func (b *Bitbucket) Labels(context.Context, func(Label) error) error         { return nil }
func (b *Bitbucket) Milestones(context.Context, func(Milestone) error) error { return nil }
func (b *Bitbucket) Releases(context.Context, func(Release) error) error     { return nil }

// ImportIssues no trae nada: Bitbucket Cloud ya no tiene issues, y no tenerlos no es un error.
func (b *Bitbucket) ImportIssues(context.Context, IssueEnv, func(IssueProgress)) (IssueProgress, error) {
	return IssueProgress{}, nil
}

type bbUser struct {
	Nickname    string `json:"nickname"`
	DisplayName string `json:"display_name"`
	UUID        string `json:"uuid"`
}

// bbPlain deja un nombre de origen en una línea, sin caracteres de control ni los que harían una mención o una referencia.
func bbPlain(s, drop string) string {
	s = strings.Map(func(c rune) rune {
		switch {
		case unicode.IsSpace(c):
			return ' '
		case !unicode.IsPrint(c), strings.ContainsRune(drop, c):
			return -1
		}
		return c
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func bbName(u *bbUser) string {
	if u == nil {
		return ""
	}
	name := u.Nickname
	if name == "" {
		name = u.DisplayName
	}
	return issueimport.Clip(bbPlain(name, "@#<>"), 100)
}

// pullURL es la dirección de un pull request. Se arma aquí: las que manda el origen no se usan.
func (b *Bitbucket) pullURL(number int) string {
	return b.bb.Repo().URL() + "/pull-requests/" + strconv.Itoa(number)
}

type bbEnd struct {
	Branch *struct {
		Name string `json:"name"`
	} `json:"branch"`
	Commit *struct {
		Hash string `json:"hash"` // abreviado
	} `json:"commit"`
}

func (e *bbEnd) hash() string {
	if e == nil || e.Commit == nil {
		return ""
	}
	return issueimport.Clip(e.Commit.Hash, 64)
}

func (e *bbEnd) name() string {
	if e == nil || e.Branch == nil {
		return ""
	}
	return issueimport.Clip(bbPlain(e.Branch.Name, ""), 250)
}

func (b *Bitbucket) PullRequests(ctx context.Context, fn func(PullRequest) error) error {
	return b.pulls(ctx, []string{"MERGED", "DECLINED", "SUPERSEDED"}, fn)
}

// pulls entrega los pull requests en alguno de esos estados.
func (b *Bitbucket) pulls(ctx context.Context, states []string, fn func(PullRequest) error) error {
	type pr struct {
		Draft   bool   `json:"draft"`
		ID      int    `json:"id"`
		Title   string `json:"title"`
		Summary struct {
			Raw string `json:"raw"`
		} `json:"summary"`
		State       string  `json:"state"` // OPEN | MERGED | DECLINED | SUPERSEDED
		Author      *bbUser `json:"author"`
		MergeCommit *struct {
			Hash string `json:"hash"` // puede venir abreviado (CommitIndex.Find)
		} `json:"merge_commit"`
		Source      *bbEnd     `json:"source"`
		Destination *bbEnd     `json:"destination"`
		CreatedOn   time.Time  `json:"created_on"`
		UpdatedOn   time.Time  `json:"updated_on"`
		ClosedOn    *time.Time `json:"closed_on"`
	}
	q := url.Values{"state": states, "sort": {"created_on"}}
	return wrap(b.bb.Items(ctx, "/pullrequests", q, 0, func(raw json.RawMessage) error {
		var x pr
		if err := json.Unmarshal(raw, &x); err != nil {
			return issueimport.Unreadable("Bitbucket", err)
		}
		if x.ID <= 0 || x.ID > math.MaxInt32 || !slices.Contains(states, x.State) {
			return nil
		}
		p := PullRequest{Number: x.ID, Title: bbPlain(x.Title, ""), Body: x.Summary.Raw, Author: bbName(x.Author), URL: b.pullURL(x.ID),
			Merged: x.State == "MERGED", HeadRef: x.Source.name(), BaseRef: x.Destination.name(), CreatedAt: x.CreatedOn, UpdatedAt: x.UpdatedOn}
		p.Draft, p.HeadSHA, p.BaseSHA, p.AuthorKey = x.Draft, x.Source.hash(), x.Destination.hash(), "*"
		if x.Author != nil && x.Author.UUID != "" {
			p.AuthorKey = x.Author.UUID
		}
		switch {
		case x.State == "OPEN":
		case x.ClosedOn != nil:
			p.ClosedAt = *x.ClosedOn
		default:
			p.ClosedAt = x.UpdatedOn
		}
		if p.Merged {
			p.MergedAt = p.ClosedAt
			if x.MergeCommit != nil {
				p.MergeSHA = issueimport.Clip(x.MergeCommit.Hash, 64)
			}
		}
		return fn(p)
	}))
}

func (b *Bitbucket) Conversation(ctx context.Context, number int) ([]Comment, error) {
	type comment struct {
		ID      int64 `json:"id"`
		Content struct {
			Raw string `json:"raw"`
		} `json:"content"`
		User      *bbUser   `json:"user"`
		CreatedOn time.Time `json:"created_on"`
		Deleted   bool      `json:"deleted"`
		Pending   bool      `json:"pending"`
		Inline    *struct {
			Path string `json:"path"`
			From *int   `json:"from"`
			To   *int   `json:"to"`
		} `json:"inline"`
	}
	t := conversation{max: b.bb.Limits()}
	err := b.bb.Items(ctx, "/pullrequests/"+strconv.Itoa(number)+"/comments", nil, t.max.ThreadPages, func(raw json.RawMessage) error {
		var x comment
		if err := json.Unmarshal(raw, &x); err != nil {
			return issueimport.Unreadable("Bitbucket", err)
		}
		// Un comentario pendiente es de una reseña sin enviar: con el token de su autor saldría, y aquí lo vería cualquiera.
		if x.Deleted || x.Pending || strings.TrimSpace(x.Content.Raw) == "" {
			return nil
		}
		c := Comment{Kind: CommentIssue, ID: x.ID, Author: bbName(x.User), Body: x.Content.Raw, CreatedAt: x.CreatedOn,
			URL: b.pullURL(number) + "#comment-" + strconv.FormatInt(x.ID, 10)}
		if in := x.Inline; in != nil {
			c.Kind, c.Path = CommentLine, bbPlain(in.Path, "")
			switch {
			case in.To != nil:
				c.Line = *in.To
			case in.From != nil:
				c.Line = *in.From
			}
		}
		return t.add(c)
	})
	err = wrap(err)
	if err != nil && !errors.Is(err, issueimport.ErrLimit) {
		return nil, err
	}
	out := t.all
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, err
}
