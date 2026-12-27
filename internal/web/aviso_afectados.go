package web

// Avisar a los afectados de una propuesta (docs/diseno/SIMBOLOS.md): al quedar abierta, se busca quién usa en otros proyectos
// lo que quita o cambia y a quien mantiene cada uno le queda un aviso. Límites contra el ruido y las fugas: solo si quien
// responde por la propuesta puede entrar cambios en su proyecto; la búsqueda solo alcanza lo que esa cuenta lee; cada
// destinatario tiene que leer los dos proyectos; un aviso por persona, proyecto que usa y propuesta, en los resúmenes; se
// apaga en los ajustes, con «Silencio» en el proyecto o bloqueando a quien propone.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/idioma"
	"jighub/internal/jobs"
	"jighub/internal/notify"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/usos"
)

const (
	affectedPages    = 3  // tandas de la búsqueda
	affectedProjects = 20 // proyectos de los que se avisa
	affectedNames    = 6  // definiciones que se nombran en un aviso
)

// enqueueAffected deja en la cola el repaso de una propuesta. Sin cola no se avisa.
func (s *Server) enqueueAffected(ctx context.Context, p store.Project, number int) {
	if s.jobs == nil {
		return
	}
	if err := jobs.EnqueueAffectedNotice(ctx, s.jobs, jobs.AffectedNoticeArgs{ProjectID: p.ID, Number: number}); err != nil {
		slog.WarnContext(ctx, "afectados: no se pudo encolar el aviso", "proyecto", p.Slug, "propuesta", number, "error", err)
	}
}

// RunAffectedNotice implementa jobs.AffectedNoticer. Repetirlo no repite avisos.
func (s *Server) RunAffectedNotice(ctx context.Context, a jobs.AffectedNoticeArgs) error {
	if s.props == nil {
		return nil
	}
	p, err := s.q.GetProjectByID(ctx, a.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil) {
		return nil
	} else if err != nil {
		return err
	}
	pr, err := s.props.Get(ctx, p, a.Number)
	if errors.Is(err, proposals.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	if pr.Draft || pr.State != proposals.StateOpen || pr.Author.ID == uuid.Nil {
		return nil
	}
	author, err := s.q.GetUser(ctx, pr.Author.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	asker := author
	if author.Kind == "agent" && author.ResponsibleUserID != nil {
		if asker, err = s.q.GetUser(ctx, *author.ResponsibleUserID); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
	}
	ctx = authz.WithoutOrigin(authz.WithSession(ctx, nil))
	actor := authz.ActorOf(asker)
	// Una propuesta de alguien de fuera no llena la bandeja de quienes usan la biblioteca.
	if !s.authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)) {
		return nil
	}

	affected, err := s.affectedBy(ctx, p, a.Number, actor)
	if errors.Is(err, codesearch.ErrBusy) || errors.Is(err, codesearch.ErrQuota) {
		return river.JobSnooze(time.Minute)
	} else if err != nil {
		return err
	}
	names := slices.Sorted(maps.Keys(affected))
	if len(names) > affectedProjects {
		names = names[:affectedProjects]
	}
	source := s.props.Project(ctx, p).OrgSlug + "/" + p.Slug
	href := s.props.Href(ctx, p, a.Number)
	subject := "propuesta " + source + "#" + strconv.Itoa(a.Number) // idioma: no (clave guardada)
	detail, err := json.Marshal(map[string]any{"proyectos": []uuid.UUID{p.ID}, "number": a.Number, "por": author.Handle})
	if err != nil {
		return err
	}
	for _, full := range names {
		orgSlug, slug, _ := strings.Cut(full, "/")
		org, err := s.q.GetOrgBySlug(ctx, orgSlug)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return err
		}
		used, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return err
		}
		list := affected[full]
		// El título y el texto se escriben para cada destinatario, en su idioma.
		write := func(language string) (title, body string) {
			lctx := idioma.Con(ctx, language)
			names := make([]string, 0, affectedNames)
			for _, d := range list[:min(len(list), affectedNames)] {
				names = append(names, d.name+" ("+touchLabels[d.what].T(lctx)+")")
			}
			body = textos.EnjambreAgentesAfectaTexto.T(lctx, strings.Join(names, ", "))
			if len(list) > affectedNames {
				body += textos.EnjambreAgentesAfectaYMas.T(lctx, len(list)-affectedNames)
			}
			return textos.EnjambreAgentesAfectaTitulo.T(lctx, author.Handle, source, full), body + "."
		}
		if err := s.tellAffected(ctx, p, used, author.ID, asker.ID, write, store.InsertNotificationParams{ProjectID: &used.ID,
			Kind: string(notify.KindAffected), Urgency: string(notify.Summary), Subject: subject, Href: href, Detail: detail}); err != nil {
			return err
		}
	}
	return nil
}

var touchLabels = map[string]idioma.Texto{usos.TouchRemoved: textos.EnjambreAgentesTocaQuitada, usos.TouchMoved: textos.EnjambreAgentesTocaMovida,
	usos.TouchSignature: textos.EnjambreAgentesTocaFirma, usos.TouchBody: textos.EnjambreAgentesTocaCambiada}

// touchedName es una definición que toca la propuesta y cómo la toca.
type touchedName struct{ name, what string }

// affectedBy dice, por proyecto («org/nombre»), qué definiciones de las que toca la propuesta usa.
func (s *Server) affectedBy(ctx context.Context, p store.Project, number int, actor authz.Actor) (map[string][]touchedName, error) {
	held := codesearch.Enter(ctx)
	defer codesearch.Leave(held)
	if err := codesearch.Refused(held); err != nil {
		return nil, err
	}
	mem, release, err := tope.Heavy.Reserve(held, min(int64(codesearch.MemoryPerSearch), tope.Heavy.Max()))
	if err != nil {
		return nil, codesearch.ErrBusy // sin memoria: más tarde
	}
	defer release()
	in, _, err := s.impactProposal(mem, usos.ImpactQuery{Project: p}, number)
	if err != nil {
		return nil, err
	}
	out := map[string][]touchedName{}
	search := usos.Search{Authz: s.authz, Q: s.q, DB: s.pool, JD: s.jd}
	for range affectedPages {
		res, err := search.Impact(mem, actor, in)
		if err != nil {
			return nil, err
		}
		for _, x := range res.Index {
			s.enqueueSymbols(ctx, x.ID, x.Tx)
		}
		for _, x := range res.Symbols {
			name := x.Name
			if x.Scope != "" {
				name = x.Scope + "." + name
			}
			for _, user := range x.Projects {
				full := user.Org + "/" + user.Slug
				out[full] = append(out[full], touchedName{name, x.What})
			}
		}
		if res.Next == "" {
			break
		}
		in.Range.After = res.Next
	}
	return out, nil
}

// tellAffected deja el aviso a quien mantiene used y puede leer también source.
func (s *Server) tellAffected(ctx context.Context, source, used store.Project, author, asker uuid.UUID, write func(language string) (title, body string), n store.InsertNotificationParams) error {
	ids, err := notify.Maintainers(ctx, s.q, s.authz, used)
	if err != nil {
		return err
	}
	var people []store.User
	for _, id := range ids {
		if id == author || id == asker {
			continue
		}
		u, err := s.q.GetUser(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return err
		}
		people = append(people, u)
	}
	silenced, err := notify.Silenced(ctx, s.q, author, people)
	if err != nil {
		return err
	}
	readers := notify.NewReader(s.q)
	for _, u := range people {
		if silenced[u.ID] {
			continue
		}
		wants := true
		err := s.pool.QueryRow(ctx, `SELECT affects_outside FROM notification_prefs WHERE user_id = $1`, u.ID).Scan(&wants)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		level, err := s.q.GetSubscriptionLevel(ctx, store.GetSubscriptionLevelParams{UserID: u.ID, ProjectID: used.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !wants || level == string(notify.LevelSilent) {
			continue
		}
		reads := true
		for _, project := range []uuid.UUID{source.ID, used.ID} {
			ok, err := readers.UserSees(ctx, u.ID, n.Kind, project)
			if err != nil {
				return err
			}
			reads = reads && ok
		}
		if !reads {
			continue
		}
		var sent bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM notifications WHERE user_id = $1 AND project_id = $2 AND kind = $3 AND subject = $4)`,
			u.ID, used.ID, n.Kind, n.Subject).Scan(&sent); err != nil {
			return err
		}
		if sent {
			continue
		}
		n.UserID = u.ID
		n.Title, n.Body = write(u.Language)
		if _, err := s.q.InsertNotification(ctx, n); err != nil {
			return err
		}
	}
	return nil
}
