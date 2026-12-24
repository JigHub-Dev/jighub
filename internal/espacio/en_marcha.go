package espacio

// Las subidas en marcha. Una subida de historia va del cliente a jigd sin pasar por jighub (history_missing, history_put y
// history_pack, y después history_apply o push_apply) y mientras entra puede ocupar mucho más de lo que acaba ocupando: los
// objetos quedan sueltos hasta que jig empaqueta. Lo que la delata, sea cual sea la orden que la aplique, es `usage.upload_bytes`:
// lo que espera en jig (también un `blob_put` que aún no entró). Mientras dura, ese proyecto recibe todo el hueco libre de su
// dueño (dos o más, a partes iguales) y los demás conservan solo pushRoom, o menos si queda poco: su parte de la mitad del
// hueco, y sin hueco la holgura de quien no tiene sitio (holgura.go). No cambia cuánto puede ocupar el dueño ni la instalación,
// solo cómo se reparte entre sus proyectos.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

const (
	// pushRoom es lo que conserva cada uno de los demás mientras otro sube: una subida corta no llega a verse entre dos miradas
	// y tiene que caberle.
	pushRoom   = 32 << 20
	uploadIdle = 30 * time.Minute // sin que cambie lo que espera ni lo que ocupa, deja de contar
	uploadMax  = 6 * time.Hour    // ni cambiando dura más, hasta que no quede nada esperando
	uploadPoll = 10 * time.Second
	// Con jig avisando de cada subida: cada cuánto se mira cómo va la que está en marcha, para saber si se abandonó, y cada cuánto
	// se mira todo, porque un aviso puede no llegar (jig se reinició, la subida cupo en una petición).
	uploadFollow = time.Minute
	uploadReview = 30 * time.Minute
)

// upload es lo visto de un proyecto con algo esperando. Se guarda en memoria.
type upload struct {
	since, moved   time.Time // since cero: ya no espera nada
	waiting, bytes int64
	given          bool // el último reparto de este proceso le dio el hueco
}

// track anota lo visto de un proyecto y dice si le toca el hueco.
func (s *Service) track(id uuid.UUID, waiting, bytes int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.uploading[id]
	if waiting <= 0 {
		if u != nil && u.given {
			u.since = time.Time{}
		} else {
			delete(s.uploading, id)
		}
		return false
	}
	now := s.now()
	if u == nil {
		if s.uploading == nil {
			s.uploading = map[uuid.UUID]*upload{}
		}
		u = &upload{}
		s.uploading[id] = u
	}
	switch {
	case u.since.IsZero():
		u.since, u.moved = now, now
	case waiting != u.waiting || bytes != u.bytes:
		u.moved = now
	}
	u.waiting, u.bytes = waiting, bytes
	return now.Sub(u.moved) < uploadIdle && now.Sub(u.since) < uploadMax
}

// seen dice si hay algo anotado de un proyecto y si el último reparto le dio el hueco.
func (s *Service) seen(id uuid.UUID) (tracked, given bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.uploading[id]
	return u != nil, u != nil && u.given
}

// gave anota lo que hizo un reparto con un proyecto.
func (s *Service) gave(id uuid.UUID, given bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u := s.uploading[id]; u != nil {
		u.given = given
		if !given && u.since.IsZero() {
			delete(s.uploading, id)
		}
	}
}

// Uploading anota que en un proyecto de jig empezó o terminó una subida (live.Watcher.OnUpload); vacío: pudo ser en cualquiera.
func (s *Service) Uploading(jigdProject string) {
	s.note(jigdProject)
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// note deja un proyecto para la próxima mirada, sin adelantarla.
func (s *Service) note(jigdProject string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.told == nil {
		s.told = map[string]bool{}
	}
	s.told[jigdProject] = true
}

// takeTold se lleva lo que anotó Uploading y dice si hay alguna subida en marcha.
func (s *Service) takeTold() (told map[string]bool, uploading bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	told, s.told = s.told, nil
	return told, len(s.uploading) > 0
}

// Watch reparte el hueco del dueño cuando empieza o acaba una subida, hasta que ctx acabe: la subida no pasa por jighub y Sweep no
// la ve a tiempo. leads dice si a este proceso le toca el trabajo de fondo, y tells si jig avisa de ellas (Uploading): si no, se
// le pregunta cada pocos segundos.
func (s *Service) Watch(ctx context.Context, leads, tells func() bool) {
	t := time.NewTicker(uploadPoll)
	defer t.Stop()
	last := looked{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
		if !leads() {
			s.takeTold() // quien tome el relevo empieza por mirarlo todo
			last = looked{}
			continue
		}
		if err := s.lookUploads(ctx, tells(), &last); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "espacio: no se pudo atender las subidas en marcha", "error", err)
		}
	}
}

// looked es cuándo se miró por última vez todo y lo que está en marcha.
type looked struct{ all, going time.Time }

// lookUploads es una mirada de Watch: a lo avisado, a lo que está en marcha si ya toca, o a todo si jig no avisa o toca repaso.
func (s *Service) lookUploads(ctx context.Context, tells bool, last *looked) error {
	told, uploading := s.takeTold()
	now := s.now()
	switch {
	case !tells || told[""] || now.Sub(last.all) >= uploadReview:
		if err := s.CheckUploads(ctx); err != nil {
			last.all = time.Time{}
			return err
		}
		last.all, last.going = now, now
	case len(told) > 0 || uploading && now.Sub(last.going) >= uploadFollow:
		last.going = now
		err := s.checkUploads(ctx, func(p store.ListStorageProjectsRow, tracked bool) bool { return tracked || told[p.JigdProject] })
		if err != nil {
			for name := range told {
				s.note(name)
			}
		}
		return err
	}
	return nil
}

// CheckUploads mira los proyectos donde cabe esperar una subida: vacíos o casi, cambiados hace poco o con algo ya anotado.
func (s *Service) CheckUploads(ctx context.Context) error {
	return s.checkUploads(ctx, func(p store.ListStorageProjectsRow, tracked bool) bool {
		return tracked || p.Tip <= 1 || p.ChangedAt.Valid && s.now().Sub(p.ChangedAt.Time) < activeFor
	})
}

// checkUploads pregunta a jig por los proyectos que diga which y reparte el hueco de los dueños a los que les cambió algo.
func (s *Service) checkUploads(ctx context.Context, which func(p store.ListStorageProjectsRow, tracked bool) bool) error {
	if !s.Enforced() {
		return nil
	}
	ctx = cross(ctx)
	q := store.New(s.pool)
	orgs, err := q.ListOrgsWithStorage(ctx)
	if err != nil {
		return err
	}
	projects, err := q.ListStorageProjects(ctx, orgs)
	if err != nil {
		return err
	}
	holds, err := q.ListStorageHolds(ctx, orgs)
	if err != nil {
		return err
	}
	held := map[uuid.UUID]int64{}
	for _, h := range holds {
		held[h.ProjectID] += h.Bytes
	}
	var failed []error
	done := map[Owner]bool{}
	for _, p := range projects {
		tracked, given := s.seen(p.ID)
		if !which(p, tracked) {
			continue
		}
		u, err := s.jig.Usage(ctx, p.JigdProject)
		if errors.Is(err, jigd.ErrUnavailable) {
			s.note(p.JigdProject)
			continue
		}
		if err != nil {
			continue // que jig no tenga el proyecto lo cuenta Sweep
		}
		// Empaquetar lo recién entrado no mueve el tronco: sin mirar si encogió, lo anotado se quedaría con los objetos sueltos.
		if s.track(p.ID, max(u.UploadBytes-held[p.ID], 0), u.Billable()) == given && u.Billable() >= p.Bytes {
			continue
		}
		o, err := s.OwnerOf(ctx, p.OrgID)
		if err == nil && !done[o] {
			done[o] = true
			_, err = s.Balance(ctx, o, 0, nil)
		}
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", p.JigdProject, err))
		}
	}
	return errors.Join(failed...)
}
