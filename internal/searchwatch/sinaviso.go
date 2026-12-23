package searchwatch

// Lo que una búsqueda guardada no puede vigilar: un proyecto con tantas líneas coincidentes que la lista sale cortada y no se sabe
// cuál es nueva. Se apunta en code_search_state.cut y se dice a quien la guardó, solo de los proyectos que puede leer al enseñarlo.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/rls"
)

const (
	firstPassWall = 4 * time.Second // lo que puede alargar guardar una búsqueda
	crowdedShown  = 10              // proyectos que se nombran; los demás se cuentan
)

// CrowdedNote es la frase que se enseña con los proyectos de una búsqueda en los que no cabe; "" sin ninguno.
func CrowdedNote(projects []string) string {
	if len(projects) == 0 {
		return ""
	}
	shown := projects
	rest := ""
	if len(shown) > crowdedShown {
		shown, rest = shown[:crowdedShown], " y "+strconv.Itoa(len(projects)-crowdedShown)+" más"
	}
	return "No avisa de " + strings.Join(shown, ", ") + rest + ": hay " + strconv.Itoa(maxLines) +
		" líneas o más que coinciden. Afina la búsqueda (quítala y guarda otra más concreta)."
}

// Crowded son, por búsqueda de user, los proyectos («organización/nombre») en los que no cabe y que actor puede leer ahora.
func (s *Service) Crowded(ctx context.Context, actor authz.Actor, user uuid.UUID) (map[uuid.UUID][]string, error) {
	all := rls.Maintenance(ctx, "búsquedas guardadas: las de una persona miran varias organizaciones; se filtra por cuenta y por lo que puede leer")
	rows, err := s.pool.Query(all, `SELECT st.search_id, st.project_id FROM code_search_state st
		JOIN code_searches cs ON cs.id = st.search_id WHERE cs.user_id = $1 AND st.cut`, user)
	if err != nil {
		return nil, err
	}
	type hit struct{ Search, Project uuid.UUID }
	hits, err := pgx.CollectRows(rows, pgx.RowToStructByPos[hit])
	if err != nil || len(hits) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(hits))
	for _, h := range hits {
		if !slices.Contains(ids, h.Project) {
			ids = append(ids, h.Project)
		}
	}
	names, err := s.readableNames(all, actor, ids)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID][]string{}
	for _, h := range hits {
		if name := names[h.Project]; name != "" {
			out[h.Search] = append(out[h.Search], name)
		}
	}
	for _, list := range out {
		slices.Sort(list)
	}
	return out, nil
}

// readableNames son los nombres («organización/proyecto») de los de ids que actor puede leer ahora.
func (s *Service) readableNames(ctx context.Context, actor authz.Actor, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	readable, err := authz.New(s.q).ReadableAmong(ctx, actor, ids)
	if err != nil {
		return nil, err
	}
	names, orgs := map[uuid.UUID]string{}, map[uuid.UUID]string{}
	for _, p := range readable {
		slug, known := orgs[p.OrgID]
		if !known {
			o, err := s.q.GetOrg(ctx, p.OrgID)
			if err != nil {
				return nil, err
			}
			slug, orgs[p.OrgID] = o.Slug, o.Slug
		}
		names[p.ID] = codesearch.Target{Project: p, Org: slug}.Name()
	}
	return names, nil
}

// FirstPass da a una búsqueda recién guardada su primer pase, que solo apunta, para decir ya en qué proyectos no cabe. Lo que no
// alcance en su plazo lo mira el trabajo de siempre; un fallo no estropea el guardado.
func (s *Service) FirstPass(ctx context.Context, user, id uuid.UUID) {
	if s.jd == nil {
		return
	}
	ctx, cancel := context.WithTimeout(rls.Maintenance(ctx, "búsquedas guardadas: el primer pase mira los proyectos que la cuenta lee"), firstPassWall+lookLimit)
	defer cancel()
	var d due
	err := s.pool.QueryRow(ctx, `SELECT id, user_id, query, regex, match_case, whole_word, cursor, goal FROM code_searches
		WHERE id = $1 AND user_id = $2 AND checked_at = 'epoch'`, id, user).Scan(&d.ID, &d.User, &d.Query, &d.Regex, &d.Case, &d.Word, &d.Cursor, &d.Goal)
	if errors.Is(err, pgx.ErrNoRows) {
		return // ya se miró
	}
	if err == nil {
		var cursor string
		if cursor, err = s.check(ctx, d, time.Now().Add(firstPassWall), map[uuid.UUID]int{}); err == nil {
			_, err = s.pool.Exec(ctx, `UPDATE code_searches SET checked_at = now(), cursor = $2 WHERE id = $1`, d.ID, cursor)
		}
	}
	if err != nil {
		slog.WarnContext(ctx, "búsquedas guardadas: sin primer pase", "busqueda", id, "error", err)
	}
}
