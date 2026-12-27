package migrate

// Las discusiones de GitHub solo salen por GraphQL (docs/diseno/traer-discusiones.md). Los campos están comprobados contra el
// esquema público (docs.github.com/public/fpt/schema.docs.graphql): Repository.hasDiscussionsEnabled y .discussions,
// Discussion.comments, DiscussionComment.replies, isMinimized, deletedAt e isAnswer. `first` va de 1 a 100.

import (
	"context"
	"errors"
	"time"

	"jighub/internal/issueimport"
)

var _ DiscussionSource = (*GitHub)(nil)

const (
	ghDiscussionPage = 20
	ghCommentPage    = 50
	ghReplyPage      = 20
	// Topes de páginas: un origen que nunca acaba no tiene la migración dando vueltas.
	ghListPages   = 6000
	ghThreadPages = 200
)

const ghDiscussionsQuery = `query($owner: String!, $name: String!, $first: Int!, $after: String) {
  repository(owner: $owner, name: $name) {
    hasDiscussionsEnabled
    discussions(first: $first, after: $after, orderBy: {field: CREATED_AT, direction: ASC}) {
      totalCount
      pageInfo { hasNextPage endCursor }
      nodes {
        id number title body url closed locked createdAt
        author { login }
        category { id name slug description isAnswerable }
        labels(first: 20) { nodes { name } }
        poll { question totalVoteCount options(first: 20) { nodes { option totalVoteCount } } }
        comments { totalCount }
      }
    }
  }
}`

const ghCommentFields = `id body url createdAt isAnswer isMinimized deletedAt author { login }`

const ghThreadQuery = `query($id: ID!, $first: Int!, $replies: Int!, $after: String) {
  node(id: $id) {
    ... on Discussion {
      comments(first: $first, after: $after) {
        pageInfo { hasNextPage endCursor }
        nodes {
          ` + ghCommentFields + `
          replies(first: $replies) { pageInfo { hasNextPage endCursor } nodes { ` + ghCommentFields + ` } }
        }
      }
    }
  }
}`

const ghRepliesQuery = `query($id: ID!, $first: Int!, $after: String) {
  node(id: $id) {
    ... on DiscussionComment {
      replies(first: $first, after: $after) { pageInfo { hasNextPage endCursor } nodes { ` + ghCommentFields + ` } }
    }
  }
}`

type ghPageInfo struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}

// next dice si hay otra página de verdad: un cursor vacío o repetido no lo es.
func (p ghPageInfo) next(prev any) bool {
	return p.HasNextPage && p.EndCursor != "" && prev != any(p.EndCursor)
}

type ghComment struct {
	ID          string     `json:"id"`
	Body        string     `json:"body"`
	URL         string     `json:"url"`
	CreatedAt   time.Time  `json:"createdAt"`
	IsAnswer    bool       `json:"isAnswer"`
	IsMinimized bool       `json:"isMinimized"`
	DeletedAt   *time.Time `json:"deletedAt"`
	Author      *ghUser    `json:"author"`
}

type ghReplies struct {
	PageInfo ghPageInfo  `json:"pageInfo"`
	Nodes    []ghComment `json:"nodes"`
}

type ghDiscussion struct {
	ID        string    `json:"id"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	URL       string    `json:"url"`
	Closed    bool      `json:"closed"`
	Locked    bool      `json:"locked"`
	CreatedAt time.Time `json:"createdAt"`
	Author    *ghUser   `json:"author"`
	Category  struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		Slug         string `json:"slug"`
		Description  string `json:"description"`
		IsAnswerable bool   `json:"isAnswerable"`
	} `json:"category"`
	Labels *struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	Poll *struct {
		Question       string `json:"question"`
		TotalVoteCount int    `json:"totalVoteCount"`
		Options        *struct {
			Nodes []struct {
				Option         string `json:"option"`
				TotalVoteCount int    `json:"totalVoteCount"`
			} `json:"nodes"`
		} `json:"options"`
	} `json:"poll"`
	Comments struct {
		TotalCount int `json:"totalCount"`
	} `json:"comments"`
}

// Authenticated dice si hay token: GraphQL no contesta sin él.
func (g *GitHub) Authenticated() bool { return g.gh.Authenticated() }

// Visibility es la del repositorio ahora: public, internal o private.
func (g *GitHub) Visibility(ctx context.Context) (string, error) {
	v, err := g.gh.Visibility(ctx)
	return v, wrap(err)
}

// query hace una consulta; si la respuesta no cabe, la repite con páginas cinco veces menores (las variables de sizes) y el
// mismo cursor. vars conserva el tamaño reducido para las páginas siguientes.
func (g *GitHub) query(ctx context.Context, q string, vars map[string]any, out any, sizes ...string) error {
	for {
		err := g.gh.GraphQL(ctx, q, vars, out)
		if err == nil || errors.Is(err, issueimport.ErrBudget) || !errors.Is(err, issueimport.ErrLimit) {
			return wrap(err)
		}
		shrunk := false
		for _, k := range sizes {
			if n, _ := vars[k].(int); n > 1 {
				vars[k], shrunk = max(1, n/5), true
			}
		}
		if !shrunk {
			return err
		}
	}
}

// Discussions entrega las discusiones de la más antigua a la más nueva, con el total que dice el origen. enabled es falso si
// el repositorio las tiene apagadas.
func (g *GitHub) Discussions(ctx context.Context, fn func(Discussion, int) error) (enabled bool, err error) {
	repo := g.gh.Repo()
	vars := map[string]any{"owner": repo.Owner, "name": repo.Name, "first": ghDiscussionPage, "after": nil}
	for range ghListPages {
		var out struct {
			Repository *struct {
				HasDiscussionsEnabled bool `json:"hasDiscussionsEnabled"`
				Discussions           struct {
					TotalCount int            `json:"totalCount"`
					PageInfo   ghPageInfo     `json:"pageInfo"`
					Nodes      []ghDiscussion `json:"nodes"`
				} `json:"discussions"`
			} `json:"repository"`
		}
		if err := g.query(ctx, ghDiscussionsQuery, vars, &out, "first"); err != nil {
			return true, err
		}
		if out.Repository == nil {
			return true, &PermanentError{Code: CodeNotFound, Msg: "GitHub no encontró el repositorio"} // idioma: no (se guarda en la migración)
		}
		if !out.Repository.HasDiscussionsEnabled {
			return false, nil
		}
		list := out.Repository.Discussions
		for _, x := range list.Nodes {
			if x.ID == "" || x.Number <= 0 {
				continue
			}
			if err := fn(x.neutral(), list.TotalCount); err != nil {
				return true, err
			}
		}
		if !list.PageInfo.next(vars["after"]) {
			return true, nil
		}
		vars["after"] = list.PageInfo.EndCursor
	}
	return true, overLimit("la lista de discusiones del origen no acaba") // idioma: no (se guarda en la migración)
}

func (x ghDiscussion) neutral() Discussion {
	d := Discussion{ID: issueimport.Clip(x.ID, 200), Number: x.Number, Title: issueimport.Clip(x.Title, 1000), Body: issueimport.Clip(x.Body, maxBodyText),
		URL: issueimport.Clip(x.URL, 2000), Author: issueimport.Clip(login(x.Author), 100), Closed: x.Closed, Locked: x.Locked, CreatedAt: x.CreatedAt,
		Comments: x.Comments.TotalCount,
		Category: DiscussionCategory{ID: issueimport.Clip(x.Category.ID, 200), Name: issueimport.Clip(x.Category.Name, 200), Slug: issueimport.Clip(x.Category.Slug, 100),
			Description: issueimport.Clip(x.Category.Description, 1000), Answerable: x.Category.IsAnswerable}}
	if x.Labels != nil {
		for _, l := range x.Labels.Nodes[:min(len(x.Labels.Nodes), 20)] {
			d.Labels = append(d.Labels, issueimport.Clip(l.Name, 100))
		}
	}
	if p := x.Poll; p != nil {
		poll := &DiscussionPoll{Question: issueimport.Clip(p.Question, 500), Votes: p.TotalVoteCount}
		if p.Options != nil {
			for _, o := range p.Options.Nodes[:min(len(p.Options.Nodes), 20)] {
				poll.Options = append(poll.Options, DiscussionPollOption{Text: issueimport.Clip(o.Option, 300), Votes: o.TotalVoteCount})
			}
		}
		d.Poll = poll
	}
	return d
}

// thread junta los comentarios de una discusión hasta los mismos topes que los de un issue. Lo oculto o borrado en el origen
// no se trae (quedaría más visible que allí) y se cuenta.
type ghThread struct {
	DiscussionThread
	bytes int
	max   issueimport.Limits
}

// add devuelve falso cuando ya no cabe nada más.
func (t *ghThread) add(c ghComment, parent string) bool {
	if c.IsMinimized || c.DeletedAt != nil {
		t.Hidden++
		return true
	}
	body := issueimport.Clip(c.Body, maxBodyText)
	if len(t.Comments) >= t.max.Comments || t.bytes+len(body) > t.max.CommentBytes {
		t.Cut = true
		return false
	}
	t.bytes += len(body)
	t.Comments = append(t.Comments, DiscussionComment{ID: issueimport.Clip(c.ID, 200), ReplyTo: parent, Author: issueimport.Clip(login(c.Author), 100), Body: body,
		URL: issueimport.Clip(c.URL, 2000), Answer: c.IsAnswer, CreatedAt: c.CreatedAt})
	return true
}

// Thread lee los comentarios de una discusión con sus respuestas: cada respuesta va detrás del comentario al que contesta.
func (g *GitHub) Thread(ctx context.Context, d Discussion) (DiscussionThread, error) {
	t := ghThread{max: g.gh.Limits()}
	// Lo que no cabe ni pidiéndolo de uno en uno corta la conversación ahí, y se dice.
	stop := func(err error) (DiscussionThread, error) {
		if errors.Is(err, issueimport.ErrLimit) && !errors.Is(err, issueimport.ErrBudget) {
			t.Cut = true
			return t.DiscussionThread, nil
		}
		return DiscussionThread{}, err
	}
	vars := map[string]any{"id": d.ID, "first": ghCommentPage, "replies": ghReplyPage, "after": nil}
	pages := 0
	for {
		var out struct {
			Node *struct {
				Comments struct {
					PageInfo ghPageInfo `json:"pageInfo"`
					Nodes    []struct {
						ghComment
						Replies ghReplies `json:"replies"`
					} `json:"nodes"`
				} `json:"comments"`
			} `json:"node"`
		}
		if pages++; pages > ghThreadPages {
			t.Cut = true
			return t.DiscussionThread, nil
		}
		if err := g.query(ctx, ghThreadQuery, vars, &out, "first", "replies"); err != nil {
			return stop(err)
		}
		if out.Node == nil {
			return t.DiscussionThread, nil
		}
		for _, c := range out.Node.Comments.Nodes {
			if !t.add(c.ghComment, "") {
				return t.DiscussionThread, nil
			}
			replies := c.Replies
			more := map[string]any{"id": c.ID, "first": ghCommentPage, "after": nil}
			for {
				for _, rp := range replies.Nodes {
					if !t.add(rp, c.ID) {
						return t.DiscussionThread, nil
					}
				}
				if !replies.PageInfo.next(more["after"]) {
					break
				}
				more["after"] = replies.PageInfo.EndCursor
				var next struct {
					Node *struct {
						Replies ghReplies `json:"replies"`
					} `json:"node"`
				}
				if pages++; pages > ghThreadPages {
					t.Cut = true
					return t.DiscussionThread, nil
				}
				if err := g.query(ctx, ghRepliesQuery, more, &next, "first"); err != nil {
					return stop(err)
				}
				if next.Node == nil {
					break
				}
				replies = next.Node.Replies
			}
		}
		if !out.Node.Comments.PageInfo.next(vars["after"]) {
			return t.DiscussionThread, nil
		}
		vars["after"] = out.Node.Comments.PageInfo.EndCursor
	}
}

const ghDiscussionHTMLQuery = `query($id: ID!, $first: Int!, $replies: Int!, $after: String) {
  node(id: $id) {
    ... on Discussion {
      bodyHTML
      comments(first: $first, after: $after) {
        pageInfo { hasNextPage endCursor }
        nodes { bodyHTML replies(first: $replies) { nodes { bodyHTML } } }
      }
    }
  }
}`

// discussionHTML es el texto ya pintado de la discusión y sus respuestas: en un repositorio privado las imágenes solo se abren
// con las direcciones firmadas que lleva. De las respuestas a un comentario solo se mira la primera página.
func (g *GitHub) discussionHTML(ctx context.Context, id string) ([]string, error) {
	type rendered struct {
		HTML string `json:"bodyHTML"`
	}
	vars := map[string]any{"id": id, "first": ghCommentPage, "replies": ghReplyPage, "after": nil}
	var pages []string
	for n := 0; n < ghThreadPages; n++ {
		var out struct {
			Node *struct {
				rendered
				Comments struct {
					PageInfo ghPageInfo `json:"pageInfo"`
					Nodes    []struct {
						rendered
						Replies struct {
							Nodes []rendered `json:"nodes"`
						} `json:"replies"`
					} `json:"nodes"`
				} `json:"comments"`
			} `json:"node"`
		}
		if err := g.query(ctx, ghDiscussionHTMLQuery, vars, &out, "first", "replies"); err != nil {
			return pages, err
		}
		if out.Node == nil {
			break
		}
		pages = append(pages, out.Node.HTML)
		for _, c := range out.Node.Comments.Nodes {
			pages = append(pages, c.HTML)
			for _, reply := range c.Replies.Nodes {
				pages = append(pages, reply.HTML)
			}
		}
		if !out.Node.Comments.PageInfo.next(vars["after"]) {
			break
		}
		vars["after"] = out.Node.Comments.PageInfo.EndCursor
	}
	return pages, nil
}
