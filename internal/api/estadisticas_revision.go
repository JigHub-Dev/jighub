package api

// Métricas de revisión y de reglas saltadas (docs/diseno/ESTADISTICAS.md, «Revisión»). Son de los miembros del proyecto y no
// van por persona.

import (
	"bytes"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/estadisticas"
)

type reviewWaitJSON struct {
	Count int `json:"count"`
	// MedianSeconds es null si no hay ninguno.
	MedianSeconds *int64 `json:"median_seconds"`
	// P90Seconds es el percentil 90; null si no hay ninguno.
	P90Seconds *int64 `json:"p90_seconds"`
}

type reviewWeekJSON struct {
	Since            time.Time      `json:"since"`
	Opened           int            `json:"opened"`
	TimeToFirstHuman reviewWaitJSON `json:"time_to_first_human_review"`
	TimeToMerge      reviewWaitJSON `json:"time_to_merge"`
}

type reviewTurnJSON struct {
	// Role es zone, author, reviewer, merge o anyone.
	Role string `json:"role"`
	// Who va vacío si no es nadie en concreto.
	Who string `json:"who"`
	// Kind es person, agent o vacío.
	Kind  string    `json:"kind"`
	Since time.Time `json:"since"`
}

type reviewWaitingProposalJSON struct {
	Number       int              `json:"number"`
	Title        string           `json:"title"`
	Author       string           `json:"author"`
	AuthorKind   string           `json:"author_kind"`
	Version      int              `json:"version"`
	OpenedAt     time.Time        `json:"opened_at"`
	WaitingSince time.Time        `json:"waiting_since"`
	WaitingOn    []reviewTurnJSON `json:"waiting_on"`
}

type reviewWaitingJSON struct {
	Open      int                         `json:"open"`
	OnPeople  int                         `json:"on_people"`
	OnAgents  int                         `json:"on_agents"`
	OnNobody  int                         `json:"on_nobody"`
	Truncated bool                        `json:"truncated"`
	Proposals []reviewWaitingProposalJSON `json:"proposals"`
}

type reviewLandsJSON struct {
	Entered          int            `json:"entered"`
	ReviewedBefore   int            `json:"reviewed_before"`
	ReviewedAfter    int            `json:"reviewed_after"`
	AgentsOnly       int            `json:"agents_only"`
	Unreviewed       int            `json:"unreviewed"`
	TimeToFirstHuman reviewWaitJSON `json:"time_to_first_human_review"`
}

type reviewProposalsJSON struct {
	Opened             int            `json:"opened"`
	ReviewedByPerson   int            `json:"reviewed_by_person"`
	AgentsOnly         int            `json:"agents_only"`
	Unreviewed         int            `json:"unreviewed"`
	Merged             int            `json:"merged"`
	MergedWithoutHuman int            `json:"merged_without_person"`
	TimeToFirstHuman   reviewWaitJSON `json:"time_to_first_human_review"`
	TimeToApproval     reviewWaitJSON `json:"time_to_approval"`
	TimeToMerge        reviewWaitJSON `json:"time_to_merge"`
	TimeToFirstAgent   reviewWaitJSON `json:"time_to_first_agent_review"`
}

type reviewGroupJSON struct {
	Authors   string              `json:"authors"`
	Lands     reviewLandsJSON     `json:"lands"`
	Proposals reviewProposalsJSON `json:"proposals"`
}

type reviewSkipsJSON struct {
	WithoutCheck       int `json:"entered_without_check"`
	DuringFreeze       int `json:"entered_during_freeze"`
	FreezePasses       int `json:"freeze_passes"`
	DeployWaitsSkipped int `json:"deployment_waits_skipped"`
}

type reviewStatsJSON struct {
	Days      int               `json:"days"`
	Since     time.Time         `json:"since"`
	Truncated bool              `json:"truncated"`
	Totals    reviewGroupJSON   `json:"totals"`
	ByAuthor  []reviewGroupJSON `json:"by_author"`
	Skips     reviewSkipsJSON   `json:"skipped_rules"`
	ByWeek    []reviewWeekJSON  `json:"by_week"`
	Waiting   reviewWaitingJSON `json:"waiting"`
}

func (a *API) registerReviewStats() {
	a.handle("GET "+projectGroup+"/stats/review", a.need(a.reviewStats))
}

func init() {
	docs["GET "+projectGroup+"/stats/review"] = opDoc{Tag: tVivo, Summary: "Revisión y reglas saltadas", Perm: authz.ProjectRead, Resp: reviewStatsJSON{},
		Query: []Param{
			{Name: "days", In: "query", Type: "integer", Desc: "7, 30 (por defecto) o 90, contando hoy (días UTC)."},
			{Name: "format", In: "query", Type: "string", Desc: "`csv` para descargarlo."},
		},
		Desc: "Solo miembros (403 a quien no lo es). Cuánto de lo que entra en principal y de las propuestas lo mira una persona, cuánto tarda " +
			"la primera revisión y la aprobación, y cuántas veces se entró sin `check` o durante una congelación. La revisión de un agente " +
			"se cuenta aparte y la del propio autor no cuenta. `authors` es `total`, `person`, `agent` o `unlinked`. Las esperas van con " +
			"mediana y percentil 90, hasta la unión incluida; `by_week` las da de siete en siete días. `waiting` son las propuestas abiertas " +
			"y listas que más llevan esperando hoy y a quién, sin contar con `days`."}
}

func reviewWait(e estadisticas.Espera) reviewWaitJSON {
	j := reviewWaitJSON{Count: e.N}
	if e.N > 0 {
		s, alto := int64(e.Mediana/time.Second), int64(e.P90/time.Second)
		j.MedianSeconds, j.P90Seconds = &s, &alto
	}
	return j
}

func reviewKind(a estadisticas.Autoria) string {
	switch a {
	case estadisticas.DePersona:
		return "person"
	case estadisticas.DeAgente:
		return "agent"
	}
	return ""
}

func reviewWaiting(e estadisticas.Esperando) reviewWaitingJSON {
	out := reviewWaitingJSON{Open: e.Abiertas, OnPeople: e.APersonas, OnAgents: e.AAgentes, OnNobody: e.ANadie, Truncated: e.Recortado,
		Proposals: []reviewWaitingProposalJSON{}}
	for _, p := range e.Propuestas {
		j := reviewWaitingProposalJSON{Number: p.Numero, Title: p.Titulo, Author: p.Autor, AuthorKind: reviewKind(p.Clase), Version: p.Version,
			OpenedAt: p.Abierta, WaitingSince: p.Desde, WaitingOn: []reviewTurnJSON{}}
		for _, t := range p.Turnos {
			j.WaitingOn = append(j.WaitingOn, reviewTurnJSON{Role: t.Papel, Who: t.Cuenta, Kind: reviewKind(t.Clase), Since: t.Desde})
		}
		out.Proposals = append(out.Proposals, j)
	}
	return out
}

func reviewGroup(g estadisticas.GrupoRevision) reviewGroupJSON {
	l, p := g.Lands, g.Propuestas
	return reviewGroupJSON{Authors: g.Clave,
		Lands: reviewLandsJSON{Entered: l.Entraron, ReviewedBefore: l.AntesDeEntrar, ReviewedAfter: l.Despues, AgentsOnly: l.SoloAgentes,
			Unreviewed: l.Nadie, TimeToFirstHuman: reviewWait(l.HastaRevision)},
		Proposals: reviewProposalsJSON{Opened: p.Abiertas, ReviewedByPerson: p.ConPersona, AgentsOnly: p.SoloAgentes, Unreviewed: p.SinNadie,
			Merged: p.Unidas, MergedWithoutHuman: p.UnidasSinPersona, TimeToFirstHuman: reviewWait(p.HastaRevision), TimeToApproval: reviewWait(p.HastaAprobar),
			TimeToMerge: reviewWait(p.HastaUnir), TimeToFirstAgent: reviewWait(p.HastaAgente)},
	}
}

func (a *API) reviewStats(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.member(r.Context(), c, p) {
		a.membersOnly(w, c, "Las métricas de revisión son de los miembros del proyecto.")
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	days = estadisticas.Rango(days)
	format := r.URL.Query().Get("format")
	if !knownChoice(w, http.StatusBadRequest, "bad_request", "format", format, []string{"csv"}) {
		return
	}
	now := time.Now()
	rv, err := estadisticas.CargarRevision(r.Context(), a.d.Q, p.ID, estadisticas.Desde(now, days))
	if err != nil {
		slog.Error("api: métricas de revisión", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las métricas de revisión.")
		return
	}
	if format == "csv" {
		var b bytes.Buffer
		if err := estadisticas.EscribirRevisionCSV(&b, rv); err != nil {
			slog.Error("api: métricas de revisión en CSV", "proyecto", p.ID, "error", err)
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo escribir el CSV.")
			return
		}
		estadisticas.ServirRevisionCSV(w, org.Slug+"-"+p.Slug+"-"+strconv.Itoa(days)+"d", b.Bytes(), rv.Recortado, now)
		return
	}
	need := 0
	if a.prop.Props != nil {
		set, err := a.prop.Props.ReviewSettings(r.Context(), p)
		if err != nil {
			slog.Error("api: ajustes de revisión", "proyecto", p.ID, "error", err)
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las métricas de revisión.")
			return
		}
		need = set.Need()
	}
	waiting, err := estadisticas.CargarEsperando(r.Context(), a.d.Q, p.ID, need)
	if err != nil {
		slog.Error("api: propuestas esperando", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las métricas de revisión.")
		return
	}
	out := reviewStatsJSON{Days: days, Waiting: reviewWaiting(waiting), ByWeek: []reviewWeekJSON{}, Since: rv.Desde, Truncated: rv.Recortado, Totals: reviewGroup(rv.Total), ByAuthor: []reviewGroupJSON{},
		Skips: reviewSkipsJSON{WithoutCheck: rv.SinCheck, DuringFreeze: rv.EnCongelacion, FreezePasses: rv.Pases, DeployWaitsSkipped: rv.EsperasSaltadas}}
	for _, s := range rv.Semanas {
		out.ByWeek = append(out.ByWeek, reviewWeekJSON{Since: s.Desde, Opened: s.Abiertas, TimeToFirstHuman: reviewWait(s.HastaRevision),
			TimeToMerge: reviewWait(s.HastaUnir)})
	}
	for _, g := range rv.Grupos {
		out.ByAuthor = append(out.ByAuthor, reviewGroup(g))
	}
	ok(w, out)
}
