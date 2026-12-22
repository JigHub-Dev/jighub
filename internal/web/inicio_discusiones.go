package web

import (
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// El inicio del proyecto enseña, arriba de la portada, las discusiones fijadas y los anuncios recientes, y también los primeros
// pasos de un proyecto sin archivos. Las lee quien lee el proyecto, como la lista de discusiones; con las discusiones apagadas
// o sin nada que enseñar no se pinta nada.

const (
	homePinnedMax        = 3
	homeAnnouncementsMax = 3
	homeAnnouncementDays = 30 // desde que se abrió el anuncio
)

// HomeTalk es una discusión fijada o un anuncio reciente en el inicio.
type HomeTalk struct {
	Title, Href string
	Pinned      bool // false: anuncio reciente
	At          time.Time
}

// homeTalk da primero las fijadas y luego los anuncios. Si no se pueden leer, la portada sale sin ellas.
func (s *Server) homeTalk(r *http.Request, ref ProjectRef) []HomeTalk {
	if !ref.Project.DiscussionsOn {
		return nil
	}
	ctx := r.Context()
	pinned, err := s.q.ListHomePinnedDiscussions(ctx, store.ListHomePinnedDiscussionsParams{ProjectID: ref.Project.ID, MaxRows: homePinnedMax})
	if err != nil {
		s.logErr(r, err)
		return nil
	}
	href := func(n int32) string { return ref.Base() + "/discusiones/" + strconv.Itoa(int(n)) }
	var out []HomeTalk
	shown := map[int32]bool{}
	for _, d := range pinned {
		shown[d.Number] = true
		out = append(out, HomeTalk{Title: d.Title, Href: href(d.Number), Pinned: true, At: d.CreatedAt.Time})
	}
	since := pgtype.Timestamptz{Time: time.Now().AddDate(0, 0, -homeAnnouncementDays), Valid: true}
	// Se piden de más por los anuncios que ya salieron como fijados.
	news, err := s.q.ListHomeAnnouncements(ctx, store.ListHomeAnnouncementsParams{ProjectID: ref.Project.ID, Since: since, MaxRows: homePinnedMax + homeAnnouncementsMax})
	if err != nil {
		s.logErr(r, err)
		return out
	}
	added := 0
	for _, d := range news {
		if shown[d.Number] || added == homeAnnouncementsMax {
			continue
		}
		added++
		out = append(out, HomeTalk{Title: d.Title, Href: href(d.Number), At: d.CreatedAt.Time})
	}
	return out
}
