package issueimport

import (
	"context"
	"encoding/json"
	"net/url"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
)

// Lo de este archivo lo usa internal/migrate (la migración completa de un repositorio): la importación de issues como una llamada que
// bloquea hasta terminar, y lecturas genéricas de la API de GitHub con la misma paginación y el mismo manejo del límite de peticiones.

// ImportIssues importa los issues del origen en el proyecto y espera a que termine. Es lo mismo que hace Start, pero sin goroutine ni
// estado en memoria: lo usa un trabajo de la cola, que ya lleva su propia cuenta. progress se llama más o menos cada segundo con el
// avance. Un issue que falla se cuenta y se sigue; un límite de peticiones agotado devuelve *RateLimitError.
func (m *Manager) ImportIssues(ctx context.Context, prov Provider, p conv.Project, includeClosed bool, by string, byID uuid.UUID, check func(context.Context) error, progress func(Run)) (Run, error) {
	o := prov.Origin()
	x := &run{done: make(chan struct{}), r: Run{ID: "sync", ProjectID: p.ID, OrgID: p.OrgID, Kind: o.Kind, Name: o.Name, Repo: o.Repo, Server: o.Server,
		IncludeClosed: includeClosed, Authenticated: prov.Authenticated(), By: by, ByID: byID, Status: Running, StartedAt: m.Now()}}
	stop := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if progress != nil {
					progress(x.snap())
				}
			}
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	err := func() error {
		ctx, release, err := Reserve(ctx, uuid.Nil, 0)
		if err != nil {
			return err
		}
		defer release()
		return m.importAll(ctx, x, prov, p, includeClosed, by, check)
	}()
	close(stop)
	<-finished
	out := x.snap()
	out.Requests = prov.Requests()
	out.FinishedAt = m.Now()
	if err != nil {
		out.Status = Failed
	} else {
		out.Status = Done
	}
	return out, err
}

// Repo es el repositorio de origen.
func (g *GitHub) Repo() Repo { return g.repo }

// GetJSON lee una dirección de la API del repositorio (`rest` empieza por «/», por ejemplo «/pulls/12») y decodifica el JSON en out.
func (g *GitHub) GetJSON(ctx context.Context, rest string, q url.Values, out any) error {
	_, err := g.get(ctx, g.path(rest, q), out)
	return err
}

// Items recorre una lista paginada de la API del repositorio y entrega cada elemento, todavía sin decodificar, a fn.
func (g *GitHub) Items(ctx context.Context, rest string, q url.Values, fn func(item json.RawMessage) error) error {
	if q == nil {
		q = url.Values{}
	}
	if q.Get("per_page") == "" {
		q.Set("per_page", "100")
	}
	return g.each(ctx, g.path(rest, q), g.Max.Pages, fn)
}

// Lo que sigue es el equivalente para GitLab de lo anterior: lo usa internal/migrate para leer el resto de un proyecto de GitLab con el mismo
// cliente (mismas peticiones contadas, mismo token, mismo manejo del límite).

// Project es el proyecto de origen.
func (g *GitLab) Project() GitLabProject { return g.project }

// GetJSON lee una dirección de la API del proyecto (`rest` empieza por «/», por ejemplo «/releases» o «» para el proyecto mismo) y
// decodifica el JSON en out.
func (g *GitLab) GetJSON(ctx context.Context, rest string, q url.Values, out any) error {
	_, err := g.get(ctx, g.projectPath(rest, q), out)
	return err
}

// List lee una lista que GitLab entrega entera de una vez (las páginas de la wiki), de hasta items elementos.
func (g *GitLab) List(ctx context.Context, rest string, items int, fn func(item json.RawMessage) error) error {
	_, err := g.listN(ctx, g.projectPath(rest, nil), items, fn)
	return err
}

// Items recorre una lista paginada de la API del proyecto y entrega cada elemento, todavía sin decodificar, a fn.
func (g *GitLab) Items(ctx context.Context, rest string, q url.Values, fn func(item json.RawMessage) error) error {
	if q == nil {
		q = url.Values{}
	}
	if q.Get("per_page") == "" {
		q.Set("per_page", "100")
	}
	return g.pages(ctx, rest, q, g.Max.Pages, fn)
}

// GitLabColor deja el color de una etiqueta de GitLab como seis cifras hexadecimales sin «#» («#fff» queda «ffffff»).
func GitLabColor(c string) string { return glColor(c) }
