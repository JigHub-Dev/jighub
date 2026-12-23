package issueimport

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/conv"
)

// Las reacciones del origen las puso gente que aquí no tiene cuenta, así que no se guardan como reacciones de nadie: entran como
// un recuento escrito al pie del texto importado. Solo las del juego de jighub (conv.Emojis).

// Reactions son recuentos del origen por la clave de conv.Emojis.
type Reactions map[string]int

// maxReactionCount acota un recuento: lo dice el origen, que puede ser un servidor cualquiera.
const maxReactionCount = 1_000_000

func (r Reactions) set(key string, n int) Reactions {
	if n <= 0 {
		return r
	}
	if r == nil {
		r = Reactions{}
	}
	r[key] = min(n, maxReactionCount)
	return r
}

// text es «👍 ×3, 🚀 ×1», en el orden de conv.Emojis; vacío si no hay ninguna.
func (r Reactions) text() string {
	var out []string
	for _, e := range conv.Emojis {
		if n := r[e.Key]; n > 0 {
			out = append(out, e.Glyph+" ×"+strconv.Itoa(min(n, maxReactionCount)))
		}
	}
	return strings.Join(out, ", ")
}

// ghReactions es el resumen que GitHub pone dentro de cada issue y de cada comentario: no cuesta peticiones de más.
type ghReactions struct {
	Up       int `json:"+1"`
	Down     int `json:"-1"`
	Laugh    int `json:"laugh"`
	Hooray   int `json:"hooray"`
	Confused int `json:"confused"`
	Heart    int `json:"heart"`
	Rocket   int `json:"rocket"`
	Eyes     int `json:"eyes"`
}

func (g ghReactions) neutral() Reactions {
	var r Reactions
	return r.set("+1", g.Up).set("-1", g.Down).set("risa", g.Laugh).set("celebrar", g.Hooray).set("confuso", g.Confused).
		set("corazon", g.Heart).set("cohete", g.Rocket).set("ojos", g.Eyes)
}

// glEmoji son los nombres de GitLab que tienen equivalente aquí.
var glEmoji = map[string]string{
	"thumbsup": "+1", "+1": "+1", "thumbsdown": "-1", "-1": "-1", "smile": "risa", "laughing": "risa", "tada": "celebrar",
	"confused": "confuso", "heart": "corazon", "rocket": "cohete", "eyes": "ojos",
}

// issueReactor es un origen que pide las reacciones de un issue aparte (GitLab). Solo se llama con los issues que se van a abrir
// aquí: la descripción de uno ya importado no se vuelve a escribir.
type issueReactor interface {
	IssueReactions(ctx context.Context, i Issue) (Reactions, error)
}

// IssueReactions implementa issueReactor con `award_emoji`: la lista de issues solo da 👍 y 👎. Con las mismas peticiones
// contadas y los mismos topes que el resto. Las de las notas costarían una petición por nota y no se piden.
func (g *GitLab) IssueReactions(ctx context.Context, i Issue) (Reactions, error) {
	if g.awardsClosed {
		return i.Reactions, ErrAuth
	}
	var r Reactions
	err := g.pages(ctx, "/issues/"+strconv.Itoa(i.Number)+"/award_emoji", url.Values{"per_page": {"100"}}, g.Max.ThreadPages, func(raw json.RawMessage) error {
		var a struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return g.unreadable(err)
		}
		name, _, _ := strings.Cut(a.Name, "_tone") // «thumbsup_tone3» es un 👍
		if key, ok := glEmoji[name]; ok {
			r = r.set(key, r[key]+1)
		}
		return nil
	})
	if errors.Is(err, ErrAuth) { // sin permiso no se insiste en los demás issues
		g.awardsClosed = true
	}
	if err != nil {
		return i.Reactions, err
	}
	return r, nil
}

// gtReaction son los nombres de Gitea y Forgejo que tienen equivalente aquí.
var gtReaction = map[string]string{
	"+1": "+1", "-1": "-1", "laugh": "risa", "hooray": "celebrar", "confused": "confuso", "heart": "corazon", "rocket": "cohete", "eyes": "ojos",
}

// IssueReactions implementa issueReactor: una petición por issue nuevo. Las de los comentarios no se piden.
func (g *Gitea) IssueReactions(ctx context.Context, i Issue) (Reactions, error) {
	var r Reactions
	err := g.Items(ctx, "/issues/"+strconv.Itoa(i.Number)+"/reactions", nil, func(raw json.RawMessage) error {
		var a struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return g.unreadable(err)
		}
		if key, ok := gtReaction[a.Content]; ok {
			r = r.set(key, r[key]+1)
		}
		return nil
	})
	if errors.Is(err, ErrNotFound) { // una instalación sin esa ruta
		return i.Reactions, nil
	}
	if err != nil {
		return i.Reactions, err
	}
	return r, nil
}
