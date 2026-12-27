package migrate

// La presentación del repositorio de origen (descripción, página web y temas) pasa al proyecto de aquí. Solo llena lo que
// está vacío, no trae la de un origen que lee menos gente que el proyecto, y que falle no detiene la migración.

import (
	"context"
	"log/slog"
	"strings"

	"jighub/internal/community"
	"jighub/internal/issueimport"
	"jighub/internal/store"
)

// About es cómo se presenta un repositorio en su origen.
type About struct {
	Description string
	Homepage    string
	Topics      []string
	Visibility  string // public | internal | private
}

// Presenter lo cumple un Provider que sabe leerlo.
type Presenter interface {
	About(ctx context.Context) (About, error)
}

func visibilityOf(private bool) string {
	if private {
		return "private"
	}
	return "public"
}

// About implementa Presenter.
func (g *GitHub) About(ctx context.Context) (About, error) {
	var r struct {
		Description string   `json:"description"`
		Homepage    string   `json:"homepage"`
		Topics      []string `json:"topics"`
		Private     bool     `json:"private"`
	}
	if err := g.gh.GetJSON(ctx, "", nil, &r); err != nil {
		return About{}, wrap(err)
	}
	return About{Description: r.Description, Homepage: r.Homepage, Topics: r.Topics, Visibility: visibilityOf(r.Private)}, nil
}

// About implementa Presenter.
func (g *GitLab) About(ctx context.Context) (About, error) {
	in, err := g.projectInfo(ctx)
	if err != nil {
		return About{}, err
	}
	vis := in.Visibility
	if vis != "public" && vis != "internal" {
		vis = "private"
	}
	return About{Description: in.Description, Topics: in.Topics, Visibility: vis}, nil
}

// About implementa Presenter.
func (g *Gitea) About(ctx context.Context) (About, error) {
	in, err := g.repository(ctx)
	if err != nil {
		return About{}, err
	}
	return About{Description: in.Description, Homepage: in.Website, Topics: in.Topics, Visibility: in.Visibility()}, nil
}

// About implementa Presenter.
func (b *Bitbucket) About(ctx context.Context) (About, error) {
	in, err := b.bb.Repository(ctx)
	if err != nil {
		return About{}, wrap(err)
	}
	return About{Description: in.Description, Homepage: in.Website, Visibility: in.Visibility()}, nil
}

// cleanTopics se queda con los temas del origen que aquí valen, hasta los que admite un proyecto.
func cleanTopics(raw []string) []string {
	out := []string{}
	for _, t := range raw {
		if len(out) >= 12 {
			break
		}
		got, err := community.NormalizeTopics(t)
		if err == nil && len(got) == 1 && !strings.ContainsAny(t, " ,;\n") {
			out = append(out, got[0])
		}
	}
	return out
}

// presentation llena la presentación del proyecto con la del origen.
func (r *runner) presentation(ctx context.Context) {
	src, ok := r.prov.(Presenter)
	if !ok || !r.loaded {
		return
	}
	p := r.proj
	if p.Description != "" && p.Homepage != "" && len(p.Topics) > 0 {
		return
	}
	about, err := src.About(ctx)
	if err != nil || wouldExpose(p.Visibility, about.Visibility) {
		return
	}
	set := store.SetProjectPresentationParams{ID: p.ID, Description: p.Description, Homepage: p.Homepage, Topics: p.Topics,
		DiscussionsOn: p.DiscussionsOn}
	if set.Topics == nil {
		set.Topics = []string{}
	}
	changed := false
	// La descripción va en una línea y sin caracteres invisibles; más larga de lo que cabe, se recorta.
	if d := plainLine(about.Description, community.PresentationDescMax); set.Description == "" && d != "" {
		set.Description, changed = d, true
	}
	if h := strings.TrimSpace(about.Homepage); set.Homepage == "" && h != "" && community.PresentationFault("", h) == "" {
		set.Homepage, changed = issueimport.Clip(h, 200), true
	}
	if t := cleanTopics(about.Topics); len(set.Topics) == 0 && len(t) > 0 {
		set.Topics, changed = t, true
	}
	if !changed {
		return
	}
	if err := r.s.Q.SetProjectPresentation(ctx, set); err != nil {
		slog.Warn("migrar: no se pudo poner la presentación del proyecto", "migración", r.m.ID, "error", err)
		return
	}
	r.s.note(ctx, r.m.ID, "Se puso la descripción, la web o los temas del repositorio de origen.") // idioma: no (nota guardada de la migración)
}
