package jobs

import (
	"context"
	"log/slog"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// AccessReviewRemindersArgs recuerda a los dueños la revisión de accesos (internal/accounts/revision_accesos.go); lo dispara
// el reloj una vez al día, y a cada organización le toca como mucho cada tres meses.
type AccessReviewRemindersArgs struct{}

// Kind identifica el trabajo en la cola.
func (AccessReviewRemindersArgs) Kind() string { return "access_review_reminders" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (AccessReviewRemindersArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueMail) }

type accessReviewRemindersWorker struct {
	periodicDefaults[AccessReviewRemindersArgs]
	hub  *notify.Hub
	pool *pgxpool.Pool
}

func (w *accessReviewRemindersWorker) Work(ctx context.Context, _ *river.Job[AccessReviewRemindersArgs]) error {
	q := store.New(w.pool)
	n, err := RemindAccessReviews(ctx, q, accounts.New(w.pool, authz.New(q)), w.hub, time.Now())
	if n > 0 {
		slog.Info("recordatorios de revisión de accesos", "cuántos", n)
	}
	return err
}

// RemindAccessReviews manda a los dueños los recordatorios que tocan y dice cuántos.
func RemindAccessReviews(ctx context.Context, q store.Querier, svc *accounts.Service, hub *notify.Hub, now time.Time) (int, error) {
	due, err := svc.DueAccessReminders(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range due {
		// El aviso se guarda una vez y vale para todos los dueños: va en el idioma que compartan.
		lang := sharedLanguage(ctx, q, r.Owners)
		if _, err := hub.Publish(ctx, notify.Event{Kind: notify.KindAccess, Targets: r.Owners,
			// Con este asunto no sale el correo a quien ya no está en la organización (notify.sigueEnPie).
			Subject: "acceso organizacion:" + r.Org.ID.String(),
			Title:   textos.RevisionTroncoAccesosTitulo.T(lang, r.Org.Name),
			Body:    textos.RevisionTroncoAccesosCuerpo.T(lang, accounts.ReviewDays, r.Accounts, r.Credentials),
			Href:    "/orgs/" + url.PathEscape(r.Org.Slug) + "/accesos/revision",
			Key:     "revision-accesos:" + r.Org.ID.String() + ":" + now.UTC().Format("2006-01-02")}); err != nil {
			return n, err
		}
		if err := svc.AccessReminded(ctx, r.Org.ID); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// sharedLanguage es ctx en el idioma que comparten users; si no comparten ninguno, en el de la instalación.
func sharedLanguage(ctx context.Context, q store.Querier, users []uuid.UUID) context.Context {
	language := ""
	for i, id := range users {
		u, err := q.GetUser(ctx, id)
		if err != nil || i > 0 && u.Language != language {
			return idioma.Con(ctx, "")
		}
		language = u.Language
	}
	return idioma.Con(ctx, language)
}

func registerAccessReviewReminders(workers *river.Workers, h *notify.Hub, pool *pgxpool.Pool) *river.PeriodicJob {
	river.AddWorker(workers, &accessReviewRemindersWorker{hub: h, pool: pool})
	return river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return AccessReviewRemindersArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
