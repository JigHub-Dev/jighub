package migrate

import (
	"context"
	"fmt"

	"jighub/internal/issueimport"
	"jighub/internal/store"
)

// Los topes de lo que la migración junta en memoria o anota. Los de cada respuesta son los del cliente (internal/issueimport).
const (
	maxReleases     = 2000
	maxReleaseBytes = 8 << 20 // notas de todas las versiones juntas
	maxTags         = 10000
	maxPulls        = 20000 // nuevos o puestos al día; volver a migrar sigue donde se quedó
	// La historia de git para situar lo de las ramas fusionadas: sin token caben 60 peticiones por hora.
	maxHistory          = 200000
	maxHistoryAnonymous = 4000
	// Desde feedAfter conversaciones de pull requests, los comentarios salen de las listas del repositorio, mientras quepan.
	feedAfter    = 5
	maxFeedItems = 5000
	maxFeedBytes = 16 << 20
	maxBodyText  = 100000
)

func overLimit(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{issueimport.ErrLimit}, a...)...)
}

// releaseList junta las versiones (hay que ordenarlas antes de traerlas) hasta sus topes.
type releaseList struct {
	all   []Release
	bytes int
}

func (l *releaseList) add(r Release) error {
	r.Body = issueimport.Clip(r.Body, maxBodyText)
	r.Tag, r.Title = issueimport.Clip(r.Tag, 256), issueimport.Clip(r.Title, 1000)
	r.Author, r.URL, r.CommitSHA = issueimport.Clip(r.Author, 100), issueimport.Clip(r.URL, 2000), issueimport.Clip(r.CommitSHA, 64)
	size := len(r.Body) + len(r.Tag) + len(r.Title) + len(r.URL)
	for i := range r.Files {
		r.Files[i].ID, r.Files[i].Name = issueimport.Clip(r.Files[i].ID, 2000), issueimport.Clip(r.Files[i].Name, 1000)
		size += len(r.Files[i].ID) + len(r.Files[i].Name)
	}
	if len(l.all) >= maxReleases || l.bytes+size > maxReleaseBytes {
		return overLimit("solo se traen %d versiones", len(l.all)) // idioma: no (se guarda en la migración)
	}
	l.bytes += size
	l.all = append(l.all, r)
	return nil
}

// conversation junta las intervenciones de un pull request hasta los mismos topes que los comentarios de un issue.
type conversation struct {
	all   []Comment
	bytes int
	max   issueimport.Limits
}

func (t *conversation) add(c Comment) error {
	c.Body = issueimport.Clip(c.Body, maxBodyText)
	c.Author, c.URL, c.Path = issueimport.Clip(c.Author, 100), issueimport.Clip(c.URL, 2000), issueimport.Clip(c.Path, 1000)
	if len(t.all) >= t.max.Comments || t.bytes+len(c.Body) > t.max.CommentBytes {
		return overLimit("solo se trajeron los primeros %d comentarios", len(t.all)) // idioma: no (se guarda en la migración)
	}
	t.bytes += len(c.Body)
	t.all = append(t.all, c)
	return nil
}

// oversized es cuántos elementos saltó el cliente del origen por tamaño.
func (r *runner) oversized() int {
	if o, ok := r.prov.(interface{ Oversized() int }); ok {
		return o.Oversized()
	}
	return 0
}

// leftOut cierra una pieza que llegó a un tope: lo traído se queda, y la nota dice qué falta.
func (r *runner) leftOut(ctx context.Context, piece string, pr *progress, err error) error {
	r.addNote(ctx, piece, "", "Quedó fuera: "+oneLine(err.Error()), "", "") // idioma: no (se guarda en la migración)
	pr.detail = "Se llegó a un tope: lo que faltaba quedó fuera"            // idioma: no (se guarda en la migración)
	pr.flush(ctx, true)
	if err := r.s.Q.SetMigrationStepState(ctx, store.SetMigrationStepStateParams{MigrationID: r.m.ID, Piece: piece, State: StepDone, Detail: pr.summary()}); err != nil {
		return err
	}
	r.s.note(ctx, r.m.ID, "%s: %s", PieceTitleFor(r.m.Provider, piece), oneLine(err.Error()))
	return nil
}
