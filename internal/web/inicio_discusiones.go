package web

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// El inicio del proyecto enseña, arriba de la portada, las discusiones fijadas y los anuncios recientes, y también los primeros
// pasos de un proyecto sin archivos. Las lee quien lee el proyecto, como la lista de discusiones; con las discusiones apagadas
// o sin nada que enseñar no se pinta nada.

const (
	homePinnedMax        = 3
	homeAnnouncementsMax = 3
	homeAnnouncementDays = 30 // desde que se abrió el anuncio
)

// homeTalk da primero las fijadas y luego los anuncios. Si no se pueden leer, la portada sale sin ellas.
func (s *Server) homeTalk(r *http.Request, ref vbase.ProjectRef) []vbase.HomeTalk {
	if !ref.Project.DiscussionsOn {
		return nil
	}
	ctx := r.Context()
	since := pgtype.Timestamptz{Time: time.Now().AddDate(0, 0, -homeAnnouncementDays), Valid: true}
	var pinned []store.ListHomePinnedDiscussionsRow
	var news []store.ListHomeAnnouncementsRow
	var pinnedErr, newsErr error
	_ = db.Juntas(ctx, func(ctx context.Context) error {
		pinned, pinnedErr = s.q.ListHomePinnedDiscussions(ctx, store.ListHomePinnedDiscussionsParams{ProjectID: ref.Project.ID, MaxRows: homePinnedMax})
		return nil
	}, func(ctx context.Context) error {
		// Se piden de más por los anuncios que ya salieron como fijados.
		news, newsErr = s.q.ListHomeAnnouncements(ctx, store.ListHomeAnnouncementsParams{ProjectID: ref.Project.ID, Since: since, MaxRows: homePinnedMax + homeAnnouncementsMax})
		return nil
	})
	if pinnedErr != nil {
		s.logErr(r, pinnedErr)
		return nil
	}
	href := func(n int32) string { return ref.Base() + "/discusiones/" + strconv.Itoa(int(n)) }
	var out []vbase.HomeTalk
	shown := map[int32]bool{}
	for _, d := range pinned {
		shown[d.Number] = true
		out = append(out, vbase.HomeTalk{Title: d.Title, Href: href(d.Number), Pinned: true, At: d.CreatedAt.Time})
	}
	if newsErr != nil {
		s.logErr(r, newsErr)
		return out
	}
	added := 0
	for _, d := range news {
		if shown[d.Number] || added == homeAnnouncementsMax {
			continue
		}
		added++
		out = append(out, vbase.HomeTalk{Title: d.Title, Href: href(d.Number), At: d.CreatedAt.Time})
	}
	return out
}
