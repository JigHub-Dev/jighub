package web

// Lo que el correo de «Hoy» añade desde «Mientras no mirabas» (internal/parte): lo que espera a la persona, lo que entró, lo
// revertido, lo rojo, lo atascado y el gasto de sus proyectos. Se arma con sus permisos en el momento de enviar; el texto que
// escribieron otros va en una línea y sin caracteres que no se ven, y el correo le quita los enlaces (notify/avisos.go).

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/callado"
	"jighub/internal/hoy"
	"jighub/internal/notify"
	"jighub/internal/parte"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/vistazo"
)

// mailLandedPerProject son los últimos cambios que se nombran de cada proyecto; los demás van en la cuenta.
const mailLandedPerProject = 3

// mailKeep dice qué proyectos puede nombrar el correo de una persona.
type mailKeep struct {
	narrowed bool // deja alguno fuera, por elección o porque una organización lo retiene
	has      func(store.Project) bool
}

// mailKeeps son los que eligió (ninguno: todos) menos los que silenció y los que su organización no deja salir por correo. Si
// no se puede leer la elección o lo silenciado, error: el resumen no se arma y se reintenta.
func (s *Server) mailKeeps(ctx context.Context, user uuid.UUID) (mailKeep, error) {
	_, sched, err := notify.DaySettings(ctx, s.q, user)
	if err != nil {
		return mailKeep{}, err
	}
	muted, err := callado.Projects(ctx, s.q, user)
	if err != nil {
		return mailKeep{}, err
	}
	return mailKeep{narrowed: len(sched.Projects) > 0 || len(muted) > 0 || notify.MailFenced(ctx), has: func(p store.Project) bool {
		return !muted[p.ID] && (len(sched.Projects) == 0 || slices.Contains(sched.Projects, p.ID)) && !notify.HeldFromMail(ctx, p.OrgID, p.Visibility)
	}}, nil
}

// mailReport es el parte de los proyectos de los que u es miembro y que su correo puede nombrar, entre since y until.
func (s *Server) mailReport(ctx context.Context, u store.User, since, until time.Time) (parte.Report, error) {
	if oldest := until.Add(-parte.MaxHours * time.Hour); since.Before(oldest) {
		since = oldest
	}
	sources := s.swarmReportSources()
	keep, err := s.mailKeeps(ctx, u.ID)
	if err != nil {
		return parte.Report{}, err
	}
	sources.Keep = keep.has
	return sources.All(ctx, actorOf(&u), parte.Period{Since: since.UTC(), Until: until.UTC(), Basis: parte.BasisSince})
}

// decidable quita de lo que espera las aprobaciones que quien lee no puede decidir (por su rol o por ser parte). Con la cola de
// revisión recortada no se sabe cuáles son y se dejan.
func decidable(needs []parte.Pending, sum hoy.Summary) []parte.Pending {
	if sum.ToReviewTotal > len(sum.ToReview) {
		return needs
	}
	mine := map[string]bool{}
	for _, r := range sum.ToReview {
		if r.Approval != "" {
			mine[r.Project+" "+r.Approval] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(needs), func(p parte.Pending) bool {
		id := p.ID[strings.LastIndex(p.ID, ":")+1:] // en otro tronco va como «tronco:A1»
		return p.Kind == vistazo.Approval && !mine[p.Project+" "+id]
	})
}

// mailReportLines suma el parte a las cifras del correo (con full, también sus líneas) y dice qué proyectos nombra y si pasó
// algo después de since. Lo que ya esperaba o estaba atascado antes se cuenta, pero por sí solo no hace salir un correo.
func mailReportLines(ctx context.Context, rep parte.Report, since time.Time, c *notify.DayCounts, full bool) (named []uuid.UUID, happened bool) {
	name := func(project string) {
		if id, ok := rep.ProjectIDs[project]; ok {
			named = append(named, id)
		}
	}
	add := func(to *[]string, line string) {
		if full {
			*to = append(*to, line)
		}
	}
	at := func(tx uint64) string { return "@" + strconv.FormatUint(tx, 10) }

	c.Waits = len(rep.Needs)
	for _, p := range rep.Needs {
		name(p.Project)
		happened = happened || p.Since.After(since)
		add(&c.Waiting, parte.Join(p.Project, parte.Label(ctx, p.Kind)+": "+parte.Line(p.Title)))
	}
	red := map[string]bool{} // los que ya salen en «El tronco en rojo»
	reverts := 0
	for _, p := range rep.Projects {
		if p.Lands+p.Reverts+len(p.Red)+len(p.Spend)+len(p.Deploys)+p.Verify.Count+p.Tasks.Count > 0 {
			name(p.Name)
		}
		happened = happened || p.Lands+p.Reverts > 0 || len(p.Spend) > 0 || len(p.Deploys) > 0
		for _, s := range []string{p.Verify.VerifySentence(ctx), p.Tasks.TaskSentence(ctx)} {
			if s != "" {
				add(&c.Ran, p.Name+": "+s)
			}
		}
		for _, x := range p.Deploys {
			add(&c.Deploys, p.Name+" "+parte.Line(x.Sentence(ctx)))
		}
		for _, x := range p.Landed[:min(len(p.Landed), mailLandedPerProject)] {
			add(&c.Changed, parte.Join(p.Name+" "+at(x.Tx)+" ("+parte.Line(x.Agent)+")", x.Motive))
		}
		reverts += p.Reverts
		for _, x := range p.Reverted {
			add(&c.Reverts, parte.Join(textos.EnjambreParteDeshizo2.T(ctx, p.Name+" "+at(x.Tx), at(x.OfTx), parte.Line(x.Agent)), cmp.Or(x.Why, x.Motive)))
		}
		for _, x := range p.Red {
			red[p.Name] = true
			state := textos.EnjambreParteSeRecupero.T(ctx)
			if x.Open {
				state = textos.EnjambreParteSigueRojoCorreo.T(ctx)
			}
			happened = happened || x.Opened.After(since) || x.Closed.After(since)
			add(&c.Red, p.Name+" "+state+": "+x.Summary)
		}
		if len(p.Red) > 0 {
			c.Reds++
		}
		for _, x := range p.Spend {
			add(&c.Spend, p.Name+": "+parte.Line(x.Agent)+", "+strconv.FormatInt(x.Tokens, 10)+" tokens")
		}
	}
	c.Reverted = max(c.Reverted, reverts)
	for _, p := range rep.Stuck {
		if p.Kind == vistazo.Red && red[p.Project] {
			continue
		}
		c.Stucks++
		name(p.Project)
		happened = happened || p.Since.After(since)
		add(&c.Stuck, parte.Join(p.Project, parte.Label(ctx, p.Kind)+": "+parte.Line(p.Title)))
	}
	return named, happened
}
