package api

// Gasto de tokens de los agentes (docs/API.md «Gasto de tokens»). El dato está en la máquina de cada persona, así que lo manda
// ella o su agente: es voluntario y quien lo envió lo borra. Solo cifras; la clave, el modelo y la tarea tienen un alfabeto y
// un largo en los que no cabe un texto ni una ruta larga. Sin costes en dinero.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/hechos"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

const (
	maxUsageEntries = 500
	maxUsageTokens  = 1_000_000_000_000 // por cifra y entrada
)

var (
	reUsageName = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,64}$`)
	reUsageKey  = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,120}$`)
)

type usageEntryIn struct {
	Key              string `json:"key"`
	Day              string `json:"day"`
	Model            string `json:"model"`
	InputTokens      int64  `json:"input_tokens"`
	OutputTokens     int64  `json:"output_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	Change           *int64 `json:"change,omitempty"`
	Proposal         *int64 `json:"proposal,omitempty"`
	Task             string `json:"task,omitempty"`
}

type usageIn struct {
	Entries []usageEntryIn `json:"entries"`
}

// usageRow es una fila de UpsertTokenUsage (jsonb_to_recordset).
type usageRow struct {
	Key              string `json:"key"`
	Day              string `json:"day"`
	Model            string `json:"model"`
	InputTokens      int64  `json:"input_tokens"`
	OutputTokens     int64  `json:"output_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	ChangeTx         *int64 `json:"change_tx"`
	Proposal         *int64 `json:"proposal"`
	Task             string `json:"task"`
}

type usageAcceptedJSON struct {
	Accepted int `json:"accepted"`
}

type usageDeletedJSON struct {
	Deleted int64 `json:"deleted"`
}

func (a *API) registerTokenUsage() {
	b := "/api/v1/projects/{org}/{project}/token-usage"
	a.handle("GET "+b, a.any(a.tokenUsageView)) // gasto_ver.go
	a.handle("POST "+b, a.need(a.tokenUsageReport))
	a.handle("DELETE "+b, a.need(a.tokenUsageDelete))
	a.registerTokenBudget() // presupuesto.go
}

// usageRows valida un envío entero: o entra todo o no entra nada. El mensaje no repite lo que llegó.
func usageRows(in []usageEntryIn, now time.Time) ([]usageRow, string) {
	if len(in) == 0 || len(in) > maxUsageEntries {
		return nil, fmt.Sprintf("entries lleva de 1 a %d entradas.", maxUsageEntries)
	}
	seen := map[string]bool{}
	out := make([]usageRow, 0, len(in))
	for i, e := range in {
		bad := func(what string) ([]usageRow, string) { return nil, fmt.Sprintf("entries[%d]: %s", i, what) }
		if !reUsageKey.MatchString(e.Key) {
			return bad("key lleva de 1 a 120 caracteres de A-Z a-z 0-9 . _ : / -")
		}
		if seen[e.Key] {
			return bad("key repetida en el mismo envío.")
		}
		seen[e.Key] = true
		day, err := time.Parse(time.DateOnly, e.Day)
		if err != nil || day.Year() < 2020 || day.After(now.UTC().Add(48*time.Hour)) {
			return bad("day es una fecha AAAA-MM-DD que ya haya llegado.")
		}
		if !reUsageName.MatchString(e.Model) {
			return bad("model lleva de 1 a 64 caracteres de A-Z a-z 0-9 . _ : / -")
		}
		if e.Task != "" && (!reUsageName.MatchString(e.Task) || strings.Contains(e.Task, "/")) {
			return bad("task lleva hasta 64 caracteres de A-Z a-z 0-9 . _ : -")
		}
		for _, n := range []int64{e.InputTokens, e.OutputTokens, e.CacheReadTokens, e.CacheWriteTokens} {
			if n < 0 || n > maxUsageTokens {
				return bad("las cifras de tokens son enteros de 0 a un billón.")
			}
		}
		if e.Change != nil && (*e.Change < 1 || *e.Change > maxUsageTokens) {
			return bad("change es el número de un @N.")
		}
		if e.Proposal != nil && (*e.Proposal < 1 || *e.Proposal > 1<<31-1) {
			return bad("proposal es el número de una propuesta.")
		}
		out = append(out, usageRow{Key: e.Key, Day: e.Day, Model: e.Model, InputTokens: e.InputTokens, OutputTokens: e.OutputTokens,
			CacheReadTokens: e.CacheReadTokens, CacheWriteTokens: e.CacheWriteTokens, ChangeTx: e.Change, Proposal: e.Proposal, Task: e.Task})
	}
	return out, ""
}

// tokenUsageReport guarda lo que manda quien lleva el token: la cuenta (persona o agente) sale de él, nunca del cuerpo.
func (a *API) tokenUsageReport(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	var in usageIn
	if !readJSON(w, r, &in) {
		return
	}
	rows, why := usageRows(in.Entries, time.Now())
	if why != "" {
		fail(w, http.StatusUnprocessableEntity, "invalid", why)
		return
	}
	raw, err := json.Marshal(rows)
	if err == nil && !c.actor.IsHuman() {
		var lowered int64
		lowered, err = a.d.Q.TokenUsageLowered(r.Context(), store.TokenUsageLoweredParams{ProjectID: p.ID, AccountID: c.actor.ID, Rows: raw})
		if err == nil && lowered > 0 {
			fail(w, http.StatusForbidden, "people_only", "Repetir una `key` con menos tokens o con un día anterior resta de lo que cuenta para el presupuesto: lo hace una persona. Puedes anotar lo mismo o más.")
			return
		}
	}
	if err == nil {
		err = a.d.Q.UpsertTokenUsage(r.Context(), store.UpsertTokenUsageParams{ProjectID: p.ID, AccountID: c.actor.ID, Rows: raw, OnlyUp: !c.actor.IsHuman()})
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar el gasto.")
		return
	}
	var total int64
	var days []time.Time
	for _, x := range rows {
		total += x.InputTokens + x.OutputTokens + x.CacheReadTokens + x.CacheWriteTokens
		if day, err := time.Parse(time.DateOnly, x.Day); err == nil {
			days = append(days, day)
		}
	}
	if a.budgets != nil {
		a.budgets.Reported(r.Context(), p, c.actor.ID, days) // avisa o frena
	}
	hechos.Sacar(r.Context(), a.d.Q, p, webhooks.TokenUsageReported, c.actor, map[string]any{"entries": len(rows), "total_tokens": total})
	ok(w, usageAcceptedJSON{Accepted: len(rows)})
}

// tokenUsageDelete borra lo propio: lo que envió la cuenta del token y sus agentes. Con ?key=, solo esa clave.
func (a *API) tokenUsageDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	// Comentar y no entrar: quien perdió el permiso de entrar cambios sigue pudiendo borrar lo suyo.
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "people_only", "Borrar gasto anotado no se deshace y resta de lo que cuenta para el presupuesto: lo hace una persona. Pídeselo a quien responde por ti.")
		return
	}
	key := r.URL.Query().Get("key")
	if r.URL.Query().Has("key") && !reUsageKey.MatchString(key) {
		// Una clave vacía o mal escrita no puede acabar borrándolo todo.
		fail(w, http.StatusUnprocessableEntity, "invalid", "key no tiene la forma de una clave.")
		return
	}
	n, err := a.d.Q.DeleteTokenUsage(r.Context(), store.DeleteTokenUsageParams{ProjectID: p.ID, AccountID: c.actor.ID, Key: key})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo borrar el gasto.")
		return
	}
	if n > 0 {
		a.auditProject(r, c, p, audit.TokenUsageDeleted, "token_usage", strconv.FormatInt(n, 10))
		hechos.Sacar(r.Context(), a.d.Q, p, webhooks.TokenUsageDeleted, c.actor, map[string]any{"count": n})
	}
	ok(w, usageDeletedJSON{Deleted: n})
}
