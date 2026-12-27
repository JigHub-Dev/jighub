package copiarajustes

// Los ajustes del enjambre: la cola de agentes (plazo, topes y qué hacer con lo que choca), las preguntas y las alertas de
// atasco (docs/diseno/copiar-ajustes.md, «El enjambre»). Los pone y los copia una persona con su sesión: ni un agente ni un
// token. Se leen en el origen solo siendo miembro y se escriben con las mismas funciones que sus pantallas.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/atasco"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Los ajustes del enjambre que se copian.
const (
	QueueLimits    Kind = "queue_limits"
	QueueClash     Kind = "queue_clash"
	QuestionLimits Kind = "question_limits"
	StallAlerts    Kind = "stall_alerts"
)

// SwarmKinds son los del enjambre, en el orden en que se muestran.
var SwarmKinds = []Kind{QueueLimits, QueueClash, QuestionLimits, StallAlerts}

// Swarm dice si es un ajuste del enjambre.
func (k Kind) Swarm() bool { return slices.Contains(SwarmKinds, k) }

// inSession dice que quien pide es una persona con su sesión.
func inSession(c accounts.Caller) bool { return c.Actor.IsHuman() && c.Actor.Token == nil }

// SwarmSources son los proyectos de org de los que se pueden copiar los ajustes del enjambre a target: aquellos de los que
// quien pide es miembro.
func (s *Service) SwarmSources(ctx context.Context, c accounts.Caller, org store.Organization, target store.Project) ([]store.Project, error) {
	visible, err := s.Authz.VisibleProjects(ctx, c.Actor)
	if err != nil {
		return nil, err
	}
	var out []store.Project
	for _, p := range visible {
		if p.OrgID == org.ID && p.ID != target.ID && p.JigdDoubtMs == nil && s.Authz.Member(ctx, c.Actor, authz.ProjectRes(p)) {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b store.Project) int { return strings.Compare(a.Slug, b.Slug) })
	return out, nil
}

// Pull es lo que se pide desde los ajustes de un proyecto: copiar en él los ajustes del enjambre de otro de su organización.
// No pide ser de la organización: basta con ser miembro del origen y poder cambiar los ajustes del destino. Sin apply solo
// dice qué cambiaría.
func (s *Service) Pull(ctx context.Context, c accounts.Caller, org store.Organization, target, from string, kinds []Kind, apply bool) (Report, error) {
	rep := Report{Applied: apply}
	if !inSession(c) {
		return rep, negar(accounts.KindForbidden, textos.ProyectoBaseACopEnjPersona)
	}
	en := hablar(ctx)
	for _, k := range kinds {
		if !k.Swarm() {
			return rep, refuse(accounts.KindInvalid, textos.ProyectoBaseACopEnjNoEs.T(en, string(k)))
		}
	}
	var want []Kind
	for _, k := range SwarmKinds {
		if slices.Contains(kinds, k) {
			want = append(want, k)
		}
	}
	if len(want) == 0 {
		return rep, negar(accounts.KindInvalid, textos.ProyectoBaseACopEligeQue)
	}
	if from = strings.ToLower(strings.TrimSpace(from)); from == "" {
		return rep, negar(accounts.KindInvalid, textos.ProyectoBaseACopEnjOrigen)
	}
	src, notes, err := s.readSource(ctx, en, c, org, from, want)
	if err != nil {
		return rep, err
	}
	rep.Source, rep.Notes = src.p.Slug, notes
	rep.Results = []Result{s.one(ctx, c, org, src, target, want, nil, apply)}
	return rep, nil
}

// readSwarm lee del origen lo del enjambre que se pide. Solo lo ve un miembro.
func (s *Service) readSwarm(ctx context.Context, c accounts.Caller, org store.Organization, src *source, kinds []Kind) error {
	if !slices.ContainsFunc(kinds, Kind.Swarm) {
		return nil
	}
	p := src.p
	if !s.Authz.Member(ctx, c.Actor, authz.ProjectRes(p)) {
		return refuse(accounts.KindForbidden, textos.ProyectoBaseACopEnjMiembros.T(src.en, p.Slug))
	}
	var err error
	if slices.Contains(kinds, QueueLimits) || slices.Contains(kinds, QueueClash) || slices.Contains(kinds, QuestionLimits) {
		if s.Issues == nil {
			return negar(accounts.KindConflict, textos.ProyectoBaseACopEnjSinCola)
		}
		if src.queue, err = s.Issues.QueueLimits(ctx, convProject(org, p)); err != nil {
			return err
		}
		if src.questions, err = s.Issues.QuestionLimits(ctx, convProject(org, p)); err != nil {
			return err
		}
	}
	if slices.Contains(kinds, StallAlerts) {
		if src.stalls, _, err = atasco.SettingsOf(ctx, s.Q, p.ID); err != nil {
			return err
		}
	}
	return nil
}

// change es una cifra: cómo se llama, la de ahora y la del origen.
type change struct {
	label    idioma.Texto
	old, new int
}

// changed son las líneas de las cifras que difieren, con la de ahora y la nueva; off es cómo se dice un cero.
func changed(off idioma.Texto, list ...change) []frase {
	var out []frase
	for _, x := range list {
		if x.old == x.new {
			continue
		}
		out = append(out, func(en context.Context) string {
			text := func(n int) string {
				if n == 0 && off != (idioma.Texto{}) {
					return off.T(en)
				}
				return strconv.Itoa(n)
			}
			return fmt.Sprintf("%s: %s → %s", x.label.T(en), text(x.old), text(x.new))
		})
	}
	return out
}

// save anota las líneas de un grupo; al aplicar, primero lo guarda y lo audita como su pantalla.
func (s *Service) save(ctx context.Context, c accounts.Caller, org store.Organization, p store.Project, apply bool, res *Result,
	what idioma.Texto, lines []frase, action string, detail map[string]any, do func() error) {
	if len(lines) == 0 {
		return
	}
	if apply {
		if err := do(); err != nil {
			msg := ""
			for _, known := range []error{issues.ErrQueueSettings, issues.ErrQuestionSettings, atasco.ErrSettings} {
				if errors.Is(err, known) {
					msg = enSuIdioma(res.en(), known)
				}
			}
			if msg == "" {
				msg = reason(ctx, res.en(), textos.ProyectoBaseACopAlGuardarlo, err)
			}
			res.falla(what, msg)
			return
		}
		audit.New(s.Q).Log(ctx, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "project", ResourceID: p.ID.String(), IP: c.IP,
			Detail: detail}.By(c.Actor))
	}
	res.cambia(lines...)
}

// copyQueue deja el plazo y los topes de la cola, qué hacer con lo que choca, o las dos cosas, como en el origen. Lo que no
// se eligió se queda como está.
func (s *Service) copyQueue(ctx context.Context, c accounts.Caller, org store.Organization, src source, p store.Project, kinds []Kind, apply bool, res *Result) {
	dst := convProject(org, p)
	have, err := s.Issues.QueueLimits(ctx, dst)
	if err != nil {
		res.falla(textos.ProyectoBaseACopDeCola, reason(ctx, res.en(), textos.ProyectoBaseACopAlLeerSusAjustes, err))
		return
	}
	want := have
	if slices.Contains(kinds, QueueLimits) {
		want = src.queue
		want.WaitOnClash = have.WaitOnClash
	}
	if slices.Contains(kinds, QueueClash) {
		want.WaitOnClash = src.queue.WaitOnClash
	}
	lines := changed(idioma.Texto{},
		change{textos.ProyectoBaseACopColaHoras, have.Hours, want.Hours},
		change{textos.ProyectoBaseACopColaPorAgente, have.PerAgent, want.PerAgent},
		change{textos.ProyectoBaseACopColaPorResp, have.PerOwner, want.PerOwner},
		change{textos.ProyectoBaseACopColaEnProyecto, have.PerProject, want.PerProject},
		change{textos.ProyectoBaseACopColaCaben, have.Max, want.Max},
		change{textos.ProyectoBaseACopColaIntentos, have.Tries, want.Tries})
	if have.WaitOnClash != want.WaitOnClash {
		lines = append(lines, func(en context.Context) string {
			text := func(wait bool) string {
				if wait {
					return textos.ProyectoBaseACopColaEsperar.T(en)
				}
				return textos.ProyectoBaseACopColaRepartir.T(en)
			}
			return textos.ProyectoBaseACopColaSiChoca.T(en, text(have.WaitOnClash), text(want.WaitOnClash))
		})
	}
	s.save(ctx, c, org, p, apply, res, textos.ProyectoBaseACopDeCola, lines, audit.QueueSettings, map[string]any{"horas": want.Hours,
		"por_agente": want.PerAgent, "por_responsable": want.PerOwner, "en_proyecto": want.PerProject, "en_cola": want.Max,
		"intentos": want.Tries, "esperar_por_choque": want.WaitOnClash}, func() error { return s.Issues.SetQueueLimits(ctx, dst, want) })
}

// copyQuestions deja el plazo y los topes de las preguntas como en el origen.
func (s *Service) copyQuestions(ctx context.Context, c accounts.Caller, org store.Organization, src source, p store.Project, apply bool, res *Result) {
	dst := convProject(org, p)
	have, err := s.Issues.QuestionLimits(ctx, dst)
	if err != nil {
		res.falla(textos.ProyectoBaseACopDePreguntas, reason(ctx, res.en(), textos.ProyectoBaseACopAlLeerSusAjustes, err))
		return
	}
	want := src.questions
	lines := changed(idioma.Texto{},
		change{textos.ProyectoBaseACopPregHoras, have.Hours, want.Hours},
		change{textos.ProyectoBaseACopPregPorAgente, have.PerAgent, want.PerAgent},
		change{textos.ProyectoBaseACopPregPorResp, have.PerOwner, want.PerOwner},
		change{textos.ProyectoBaseACopPregEnProyecto, have.PerProject, want.PerProject},
		change{textos.ProyectoBaseACopPregPorDia, have.PerDayOwner, want.PerDayOwner})
	s.save(ctx, c, org, p, apply, res, textos.ProyectoBaseACopDePreguntas, lines, audit.QuestionSettings, map[string]any{"horas": want.Hours,
		"por_agente": want.PerAgent, "por_responsable": want.PerOwner, "en_proyecto": want.PerProject, "por_dia": want.PerDayOwner},
		func() error { return s.Issues.SetQuestionLimits(ctx, dst, want) })
}

// copyStalls deja los umbrales de las alertas de atasco como en el origen.
func (s *Service) copyStalls(ctx context.Context, c accounts.Caller, org store.Organization, src source, p store.Project, apply bool, res *Result) {
	have, _, err := atasco.SettingsOf(ctx, s.Q, p.ID)
	if err != nil {
		res.falla(textos.ProyectoBaseACopDeAtascos, reason(ctx, res.en(), textos.ProyectoBaseACopAlLeerUmbrales, err))
		return
	}
	want := src.stalls
	lines := changed(textos.ProyectoBaseACopAlertaApagada,
		change{textos.ProyectoBaseACopAlertaSinEntrar, have.NoLandMinutes, want.NoLandMinutes},
		change{textos.ProyectoBaseACopAlertaRojo, have.RedMinutes, want.RedMinutes},
		change{textos.ProyectoBaseACopAlertaRevertido, have.RevertPercent, want.RevertPercent},
		change{textos.ProyectoBaseACopAlertaSeguidas, have.Repeat, want.Repeat},
		change{textos.ProyectoBaseACopAlertaRunner, have.RunnerMinutes, want.RunnerMinutes})
	s.save(ctx, c, org, p, apply, res, textos.ProyectoBaseACopDeAtascos, lines, audit.StallSettings, map[string]any{"sin_entrar": want.NoLandMinutes,
		"rojo": want.RedMinutes, "revertidos": want.RevertPercent, "seguidas": want.Repeat, "maquina": want.RunnerMinutes},
		func() error { return atasco.SaveSettings(ctx, s.Q, p.ID, c.Actor.ID, want) })
}
