package mcpsrv

// Una versión en MCP: leerla con sus reacciones y su discusión, reaccionar y abrir esa discusión. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type releaseGetInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Tag     string `json:"tag,omitempty" jsonschema:"etiqueta de la versión; sin ella, la última publicada"`
	Changes bool   `json:"changes,omitempty" jsonschema:"true: en vez de las notas, qué trae (cambios, propuestas e issues cerrados)"`
	Since   string `json:"since,omitempty" jsonschema:"qué trae desde esta versión anterior; sin ella y con changes, desde la publicada anterior"`
	// Readiness pide la lista de antes de publicar (versiones_antes.go).
	Readiness bool `json:"readiness,omitempty" jsonschema:"true: en vez de las notas, qué mirar antes de publicar (verde, revertidos, hito, notas); pide project.land"`
	textInput
	textFromInput
}

type releaseReactInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Tag     string `json:"tag" jsonschema:"etiqueta de la versión"`
	Emoji   string `json:"emoji" jsonschema:"+1, -1, risa, celebrar, confuso, corazon, cohete u ojos"`
	Remove  bool   `json:"remove,omitempty" jsonschema:"true: quita tu reacción"`
}

type releaseTalkInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Tag     string `json:"tag" jsonschema:"etiqueta de la versión"`
}

// releaseTalkOpenInput es releaseTalkInput con la clave de «open_release_discussion», que crea; las demás que lo usan no la admiten.
type releaseTalkOpenInput struct {
	releaseTalkInput
	idemInput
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
	Trunk      string          `json:"trunk"`
	URL        string          `json:"url"`
	Notes      string          `json:"notes"`
	Mark       string          `json:"text_version"`
	Withdrawn  string          `json:"withdrawn_reason"`
	Discussion *releaseTalk    `json:"discussion"`
	Reactions  []reactionCount `json:"reactions"`
	Assets     []struct {
		Name        string    `json:"name"`
		State       string    `json:"state"`
		Size        int64     `json:"size"`
		SHA256      string    `json:"sha256"`
		DownloadURL string    `json:"download_url"`
		Downloads   int64     `json:"downloads"`
		BuiltAt     time.Time `json:"built_at"`
		UploadedBy  string    `json:"uploaded_by"`
	} `json:"assets"`
	SHA256SumsURL string `json:"sha256sums_url"`
}

func registerReleases(srv *mcp.Server, s *session) {
	registerReleaseWriting(srv, s)      // versiones_escribir.go
	registerReleaseNoteSettings(srv, s) // notas_ajustes.go
	add(srv, "get_release", "Leer una versión", "Una versión con notas y reacciones (sin tag, la última publicada). Con changes o since, qué trae; con readiness, qué mirar antes de publicar.", true, s.getRelease)
	add(srv, "react_release", "Reaccionar a una versión", "Pone o, con remove, quita tu reacción en una versión publicada. Pide project.comment.", false, s.reactRelease)
	addCreate(srv, "open_release_discussion", "Abrir la discusión de una versión", "Abre la discusión de anuncio de una versión publicada. Solo si te lo pidieron. Pide project.land.", func(ctx context.Context, in releaseTalkOpenInput) (string, error) {
		return s.openReleaseDiscussion(ctx, in.releaseTalkInput)
	})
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
	if in.Readiness {
		return s.releaseReadiness(ctx, in, path)
	}
	if in.Changes || strings.TrimSpace(in.Since) != "" {
		return s.releaseBrings(ctx, in, path) // versiones_cambios.go
	}
	var v releaseSheet
	if err := s.get(ctx, path, &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.inProject(v.URL)
	if in.TextFrom != "" {
		id, from, err := splitTextFrom(in.TextFrom)
		if err != nil || id != "notes" {
			return "", errors.New("«text_from» de una versión es «notes@carácter», como lo dio el aviso")
		}
		t.line("Notas de %s, desde el carácter %d:", t.inline(v.Tag, 120), from)
		t.open()
		t.longMarkdown(v.Notes, from, restChunk, id)
		t.close()
		return t.finish(), nil
	}
	state := "publicada"
	if v.State == "draft" {
		state = "borrador"
	}
	if v.Prerelease {
		state += " · preliminar"
	}
	if v.Withdrawn != "" {
		state += " · RETIRADA"
	}
	t.line("Versión %s de %s · %s · %s", t.inline(v.Tag, 120), in.Project, state, versionAt(v.Trunk, v.Tx))
	t.open()
	if v.Withdrawn != "" {
		t.line("  Retirada: %s", t.inline(v.Withdrawn, 500))
	}
	t.line("  %s", t.inline(v.Title, 200))
	t.longMarkdown(v.Notes, 0, 4000, "notes")
	t.close()
	if v.Mark != "" {
		t.line("text_version: %s", t.inline(v.Mark, 40))
	}
	if len(v.Assets) > 0 {
		t.line("Archivos:")
		t.open()
		for _, a := range v.Assets {
			if a.State != "ready" {
				t.line("- %s (%s)", t.inline(a.Name, 200), t.inline(enClaro(a.State), 20))
				continue
			}
			t.line("- %s · %d B · %d descargas · sha256:%s · %s", t.inline(a.Name, 200), a.Size, a.Downloads, t.inline(a.SHA256, 64), t.inline(a.DownloadURL, 500))
			from := "generado de " + versionAt(v.Trunk, v.Tx)
			if a.UploadedBy != "" {
				from = "subido por " + t.inline(a.UploadedBy, 80) + " para " + versionAt(v.Trunk, v.Tx)
			}
			if !a.BuiltAt.IsZero() {
				from += " el " + a.BuiltAt.UTC().Format("2006-01-02 15:04") + " UTC"
			}
			t.line("  %s", from)
		}
		if v.SHA256SumsURL != "" {
			t.line("Sumas de todos (SHA256SUMS): %s", t.inline(v.SHA256SumsURL, 500))
		}
		t.close()
	}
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
