package analysis

// Avisos cuando baja la cobertura del tronco o aparecen errores nuevos: a quien los pidió y, por OnRegression, a los webhooks
// que marcaron el evento. Se mira al enviar un informe de un @N,
// contra el vigente que había de la misma herramienta y categoría; sin informe anterior no hay con qué comparar y no se avisa.
// Solo llega a quien ve los resultados (project.land) en ese momento. El aviso lleva cuentas y el nombre de la herramienta o de
// la categoría sin formato, nunca mensajes ni rutas del informe. Los de seguridad graves tienen el suyo (alerts.go).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/notify"
	"jighub/internal/store"
)

const (
	// maxFollowers son las cuentas a las que se avisa como mucho en un proyecto.
	maxFollowers = 200
	// coverageDrop son las décimas de punto que tiene que bajar la cobertura para avisar.
	coverageDrop = 5
	// errorRank es hasta qué puesto cuenta un resultado como error (sarif.go: nivel error o gravedad alta).
	errorRank = 1
)

// Regression es lo que empeoró en un envío: errores nuevos (Count, Tool) o cobertura que baja (Tool es el formato; Before y
// After, el porcentaje). Solo cuentas y nombres sin formato.
type Regression struct {
	Tx            uint64
	What          string // "errors" o "coverage"
	Count         int
	Tool          string
	Before, After string
}

// watching dice si hay que mirar qué había antes: alguien lo pidió o hay a quién contárselo.
func (s *Service) watching(to audience) bool { return len(to.users) > 0 || s.OnRegression != nil }

// Follow apunta o quita a user de los avisos del proyecto. Quien llama comprueba que puede ver los resultados.
func (s *Service) Follow(ctx context.Context, project, user uuid.UUID, follow bool) error {
	if follow {
		return s.Q.FollowAnalysis(ctx, store.FollowAnalysisParams{ProjectID: project, UserID: user})
	}
	return s.Q.UnfollowAnalysis(ctx, store.UnfollowAnalysisParams{ProjectID: project, UserID: user})
}

// Following dice si user pidió los avisos del proyecto.
func (s *Service) Following(ctx context.Context, project, user uuid.UUID) (bool, error) {
	return s.Q.IsFollowingAnalysis(ctx, store.IsFollowingAnalysisParams{ProjectID: project, UserID: user})
}

// followers reúne a quienes pidieron los avisos y hoy ven los resultados. Un fallo se anota: no puede dejar el informe sin
// guardar.
func (s *Service) followers(ctx context.Context, p store.Project) audience {
	fail := func(err error) audience {
		slog.WarnContext(ctx, "análisis: no se pudo preparar el aviso de cambios", "proyecto", p.Slug, "error", err)
		return audience{}
	}
	ids, err := s.Q.ListAnalysisFollowers(ctx, store.ListAnalysisFollowersParams{ProjectID: p.ID, Lim: maxFollowers})
	if err != nil {
		return fail(err)
	}
	if len(ids) == 0 {
		return audience{}
	}
	org, err := s.Q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return fail(err)
	}
	to := audience{name: org.Slug + "/" + p.Slug}
	readers := notify.NewReader(s.Q)
	for _, id := range ids {
		if ok, err := readers.UserSees(ctx, id, string(notify.KindAnalysis), p.ID); err != nil {
			return fail(err)
		} else if ok {
			to.users = append(to.users, id)
		}
	}
	return to
}

// previous es el informe que un envío sobre tx deja atrás: el de ese (clase, herramienta, categoría) con el @N más alto, si no
// hay ninguno posterior a tx. Con uno posterior, lo que llega es historia y no cambia lo vigente.
func previous(all []Report, kind, tool, category string, tx uint64) (Report, bool) {
	var best Report
	found := false
	for _, r := range all {
		if r.Kind != kind || r.Tool != tool || r.Category != category {
			continue
		}
		if r.Tx > tx {
			return Report{}, false
		}
		if !found || r.Tx > best.Tx {
			best, found = r, true
		}
	}
	return best, found
}

// errorBaseline son las huellas que ya había en los informes que un envío SARIF deja atrás, por herramienta; las herramientas
// sin informe anterior no salen.
func (s *Service) errorBaseline(ctx context.Context, project uuid.UUID, tx uint64, category string, tools []Tool) (map[string]map[string]bool, error) {
	all, err := s.Reports(ctx, project)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]bool{}
	for _, t := range tools {
		if _, ok := previous(all, KindSARIF, t.Name, category, tx); !ok {
			continue
		}
		prints, err := s.Q.ListAnalysisLeftBehind(ctx, store.ListAnalysisLeftBehindParams{ProjectID: project, Tool: t.Name, Category: category, Tx: int64(tx)})
		if err != nil {
			return nil, err
		}
		known := make(map[string]bool, len(prints))
		for _, f := range prints {
			known[f] = true
		}
		out[t.Name] = known
	}
	return out, nil
}

// newErrors cuenta los errores que no estaban, sin los descartados (dismissed: herramienta, categoría, huella) ni los de
// seguridad graves, que ya avisan aparte. tool es la herramienta de la que más hay.
func newErrors(tools []Tool, category string, before map[string]map[string]bool, dismissed map[[3]string]bool) (n int, tool string) {
	most := 0
	for _, t := range tools {
		known, ok := before[t.Name]
		if !ok {
			continue
		}
		seen := map[string]bool{}
		for _, f := range t.Results {
			if f.Rank <= errorRank && !graveResult(f) && !known[f.Fingerprint] && !dismissed[[3]string{t.Name, category, f.Fingerprint}] {
				seen[f.Fingerprint] = true
			}
		}
		n += len(seen)
		if len(seen) > most {
			most, tool = len(seen), t.Name
		}
	}
	return n, tool
}

func (s *Service) noticeNewErrors(ctx context.Context, p store.Project, by uuid.UUID, tx uint64, category string, to audience,
	before map[string]map[string]bool, tools []Tool) {
	rows, err := s.Q.ListProposalAnalysisDismissed(ctx, p.ID)
	if err != nil {
		slog.WarnContext(ctx, "análisis: no se pudo avisar de errores nuevos", "proyecto", p.Slug, "error", err)
		return
	}
	dismissed := make(map[[3]string]bool, len(rows))
	for _, d := range rows {
		dismissed[[3]string{d.Tool, d.Category, d.Fingerprint}] = true
	}
	n, tool := newErrors(tools, category, before, dismissed)
	if n == 0 {
		return
	}
	if s.OnRegression != nil {
		s.OnRegression(ctx, p, s.handle(ctx, by), Regression{Tx: tx, What: "errors", Count: n, Tool: neutralName(tool)})
	}
	title := fmt.Sprintf("%d errores nuevos en %s", n, to.name) // idioma: no
	if n == 1 {
		title = "Un error nuevo en " + to.name // idioma: no
	}
	body := fmt.Sprintf("En @%d, sobre todo según «%s». Míralos en Análisis.", tx, neutralName(tool)) // idioma: no
	s.noticeChange(ctx, p, tx, "analisis-errores", title, body, to)
}

// tenths es el porcentaje cubierto en décimas, hacia abajo.
func tenths(covered, total int64) int64 {
	if total <= 0 {
		return 0
	}
	return covered * 1000 / total
}

// coverageFell dice si de before a now la cobertura bajó lo bastante para avisar.
func coverageFell(before Report, covered, total int64) bool {
	return before.LinesTotal > 0 && total > 0 && tenths(before.LinesCovered, before.LinesTotal)-tenths(covered, total) >= coverageDrop
}

func percent(t int64) string { return fmt.Sprintf("%d,%d %%", t/10, t%10) }

func (s *Service) noticeCoverage(ctx context.Context, p store.Project, by uuid.UUID, tx uint64, format string, before Report,
	covered, total int64, to audience) {
	if !coverageFell(before, covered, total) {
		return
	}
	if s.OnRegression != nil {
		s.OnRegression(ctx, p, s.handle(ctx, by), Regression{Tx: tx, What: "coverage", Tool: neutralName(format),
			Before: percent(tenths(before.LinesCovered, before.LinesTotal)), After: percent(tenths(covered, total))})
	}
	title := "Baja la cobertura en " + to.name                                                               // idioma: no
	body := fmt.Sprintf("En @%d la cobertura («%s») es del %s; en @%d era del %s.", tx, neutralName(format), // idioma: no
		percent(tenths(covered, total)), before.Tx, percent(tenths(before.LinesCovered, before.LinesTotal)))
	s.noticeChange(ctx, p, tx, "analisis-cobertura", title, body, to)
}

// noticeChange deja el aviso, agrupado con el del mismo asunto de la última hora. Va al resumen, no al momento.
func (s *Service) noticeChange(ctx context.Context, p store.Project, tx uint64, subject, title, body string, to audience) {
	detail, err := json.Marshal(map[string]any{"correo": notify.CatReview})
	if err != nil {
		return
	}
	kind, href, at := string(notify.KindAnalysis), "/"+to.name+"/analisis", int64(tx)
	ctx = context.WithoutCancel(ctx) // el informe ya está guardado
	var failed error                 // la primera; que falle una persona no deja sin aviso a las demás
	for _, user := range to.users {
		_, err := s.Q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{UserID: user, ProjectID: &p.ID, Kind: kind,
			Subject: subject, Title: title, Body: body, Href: href, Detail: detail})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = s.Q.InsertNotification(ctx, store.InsertNotificationParams{UserID: user, ProjectID: &p.ID, Kind: kind,
				Urgency: string(notify.Summary), Subject: subject, Title: title, Body: body, Href: href, Tx: &at, Detail: detail})
		}
		if err != nil && failed == nil {
			failed = err
		}
	}
	if failed != nil {
		slog.WarnContext(ctx, "análisis: no se pudo avisar de un cambio", "proyecto", p.Slug, "error", failed)
	}
}
