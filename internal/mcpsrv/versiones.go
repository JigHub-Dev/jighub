package mcpsrv

// Una versión en MCP: leerla con sus reacciones y su discusión, reaccionar y abrir esa discusión. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type releaseGetInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Tag     string `json:"tag,omitempty" jsonschema:"etiqueta de la versión; sin ella, la última publicada"`
	textInput
}

type releaseReactInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Tag     string `json:"tag" jsonschema:"etiqueta de la versión"`
	Emoji   string `json:"emoji" jsonschema:"+1, -1, risa, celebrar, confuso, corazon, cohete u ojos"`
	Remove  bool   `json:"remove,omitempty" jsonschema:"true: quita tu reacción"`
}

type releaseTalkInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
	Tag     string `json:"tag" jsonschema:"etiqueta de la versión"`
}

type reactionCount struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
}

type releaseTalk struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

type releaseSheet struct {
	Tag        string          `json:"tag"`
	Title      string          `json:"title"`
	State      string          `json:"state"`
	Prerelease bool            `json:"prerelease"`
	Tx         uint64          `json:"tx"`
	URL        string          `json:"url"`
	Notes      string          `json:"notes"`
	Discussion *releaseTalk    `json:"discussion"`
	Reactions  []reactionCount `json:"reactions"`
}

func registerReleases(srv *mcp.Server, s *session) {
	add(srv, "get_release", "Leer una versión", "Una versión con sus notas, sus reacciones y, si la tiene y puedes verla, su discusión (léela con get_discussion). Sin tag, la última publicada.", true, s.getRelease)
	add(srv, "react_release", "Reaccionar a una versión", "Pone o, con remove, quita tu reacción en una versión publicada. El token necesita project.comment.", false, s.reactRelease)
	add(srv, "open_release_discussion", "Abrir la discusión de una versión", "Abre la discusión de anuncio de una versión publicada, una por versión. Solo con el token de una persona que mantiene el proyecto (project.settings): un agente con cuenta propia no puede. Ábrela solo si te lo pidieron.", false, s.openReleaseDiscussion)
}

func releasePath(project, tag string) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	if tag = strings.TrimSpace(tag); tag == "" || tag == "." || tag == ".." {
		return "", errors.New("«tag» es la etiqueta de la versión, por ejemplo v1.0")
	}
	return base + "/releases/" + url.PathEscape(tag), nil
}

func (s *session) getRelease(ctx context.Context, in releaseGetInput) (string, error) {
	tag := in.Tag
	if strings.TrimSpace(tag) == "" {
		tag = "latest"
	}
	path, err := releasePath(in.Project, tag)
	if err != nil {
		return "", err
	}
	var v releaseSheet
	if err := s.get(ctx, path, &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.inProject(v.URL)
	state := "publicada"
	if v.State == "draft" {
		state = "borrador"
	}
	if v.Prerelease {
		state += " · preliminar"
	}
	t.line("Versión %s de %s · %s · @%d", t.inline(v.Tag, 120), in.Project, state, v.Tx)
	t.open()
	t.line("  %s", t.inline(v.Title, 200))
	t.markdown(v.Notes, 4000)
	t.close()
	if len(v.Reactions) > 0 {
		var all []string
		for _, r := range v.Reactions {
			all = append(all, r.Emoji+" "+strconv.Itoa(r.Count))
		}
		t.line("Reacciones: %s", strings.Join(all, ", "))
	}
	if d := v.Discussion; d != nil {
		t.line("Discusión %d: %s", d.Number, d.URL)
	}
	t.line("\n%s", v.URL)
	return t.finish(), nil
}

func (s *session) reactRelease(ctx context.Context, in releaseReactInput) (string, error) {
	path, err := releasePath(in.Project, in.Tag)
	if err != nil {
		return "", err
	}
	path += "/reactions"
	var got struct {
		Changed bool `json:"changed"`
	}
	done, same := "Reacción puesta", "Ya tenías esa reacción"
	if in.Remove {
		done, same = "Reacción quitada", "No tenías esa reacción"
		err = s.call(ctx, http.MethodDelete, path+"?emoji="+url.QueryEscape(in.Emoji), nil, &got)
	} else {
		err = s.post(ctx, path, map[string]any{"emoji": in.Emoji}, &got)
	}
	if err != nil {
		return "", err
	}
	if !got.Changed {
		done = same
	}
	return done + " en la versión " + in.Tag + " de " + in.Project + ".", nil
}

func (s *session) openReleaseDiscussion(ctx context.Context, in releaseTalkInput) (string, error) {
	path, err := releasePath(in.Project, in.Tag)
	if err != nil {
		return "", err
	}
	var d releaseTalk
	if err := s.post(ctx, path+"/discussion", nil, &d); err != nil {
		return "", err
	}
	return "Abierta la discusión " + strconv.Itoa(d.Number) + " de la versión " + in.Tag + " de " + in.Project + ": " + d.URL, nil
}
