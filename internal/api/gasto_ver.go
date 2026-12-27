package api

// Ver el gasto de tokens (docs/API.md «Gasto de tokens»): totales de un periodo, o de un @N, por quien lo envió y modelo, y
// cuánto rindió (rinde.go de internal/estadisticas): lo cruzado con los cambios entrados y revertidos, también en CSV.
// Quién gastó y con qué modelo es de los miembros (authz.Member). Quien solo puede ver el proyecto recibe el total del periodo,
// sin líneas, y de un @N nada: su total junto a la autoría del cambio diría quién lo gastó.

import (
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/estadisticas"
	"jighub/internal/store"
)

type usageTotalsJSON struct {
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
}

type usageLineJSON struct {
	Account          string `json:"account"` // quién lo envió
	Kind             string `json:"kind"`    // person o agent
	Model            string `json:"model"`
	InputTokens      int64  `json:"input_tokens"`
	OutputTokens     int64  `json:"output_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
}

type usageViewJSON struct {
	Days   int             `json:"days,omitempty"`
	Since  string          `json:"since,omitempty"`
	Change int64           `json:"change,omitempty"`
	Total  usageTotalsJSON `json:"total"`
	Data   []usageLineJSON `json:"data"`
	Yield  *usageYieldJSON `json:"yield,omitempty"` // del periodo y solo para miembros
	// Standing es lo de cada agente que sigue en pie; solo para miembros y de sus propios días, no de los del periodo.
	Standing *usageStandingJSON `json:"standing,omitempty"`
}

type usageStandingSpanJSON struct {
	Measured int  `json:"measured"` // cambios que ya cumplieron el plazo
	Standing int  `json:"standing"` // de esos, los que seguían en pie al cumplirlo
	FewData  bool `json:"few_data"` // hay muy pocos medidos para sacar nada de la proporción
}

type usageStandingRowJSON struct {
	Account        string                `json:"account"`
	Changes        int                   `json:"changes"` // cambios entrados en esos días
	DeclaredTokens int64                 `json:"declared_tokens"`
	After7Days     usageStandingSpanJSON `json:"after_7_days"`
	After30Days    usageStandingSpanJSON `json:"after_30_days"`
}

type usageStandingJSON struct {
	WindowDays int                    `json:"window_days"`
	Agents     []usageStandingRowJSON `json:"agents"`
	Truncated  bool                   `json:"truncated"`
}

func usageStanding(e estadisticas.EnPie) *usageStandingJSON {
	span := func(p estadisticas.PlazoPie) usageStandingSpanJSON {
		return usageStandingSpanJSON{Measured: p.Medidos, Standing: p.EnPie, FewData: p.Pocos()}
	}
	out := &usageStandingJSON{WindowDays: estadisticas.VentanaPie, Agents: []usageStandingRowJSON{}, Truncated: e.Recortado}
	for _, a := range e.Agentes {
		out.Agents = append(out.Agents, usageStandingRowJSON{Account: a.Nombre, Changes: a.Cambios, DeclaredTokens: a.Tokens,
			After7Days: span(a.A7), After30Days: span(a.A30)})
	}
	return out
}

type usageYieldRowJSON struct {
	Name              string `json:"name,omitempty"`
	Kind              string `json:"kind,omitempty"` // person o agent, en las filas por quien lo envió
	Changes           int    `json:"changes"`        // cambios entrados con gasto atribuido
	Reverted          int    `json:"reverted"`
	Tokens            int64  `json:"tokens"` // lo atribuido a esos cambios
	MedianTokens      int64  `json:"median_tokens_per_change"`
	RevertedTokens    int64  `json:"reverted_tokens"`
	OtherChangeTokens int64  `json:"other_change_tokens"` // con un @N que no es un cambio entrado en principal
	UnassignedTokens  int64  `json:"unassigned_tokens"`   // sin @N
}

type usageYieldJSON struct {
	Total     usageYieldRowJSON   `json:"total"`
	Models    []usageYieldRowJSON `json:"models"`
	Accounts  []usageYieldRowJSON `json:"accounts"`
	Truncated bool                `json:"truncated"`
}

func usageYieldRow(f estadisticas.FilaRinde) usageYieldRowJSON {
	return usageYieldRowJSON{Name: f.Nombre, Changes: f.Cambios, Reverted: f.Revertidos, Tokens: f.Tokens, MedianTokens: f.Mediana,
		RevertedTokens: f.TokensRevertidos, OtherChangeTokens: f.Otros, UnassignedTokens: f.SinCambio}
}

func usageYield(r estadisticas.Rinde) *usageYieldJSON {
	y := &usageYieldJSON{Total: usageYieldRow(r.Total), Models: []usageYieldRowJSON{}, Accounts: []usageYieldRowJSON{}, Truncated: r.Recortado}
	for _, f := range r.Modelos {
		y.Models = append(y.Models, usageYieldRow(f))
	}
	for _, f := range r.Envios {
		row := usageYieldRow(f)
		row.Kind = "person"
		if f.Agente {
			row.Kind = "agent"
		}
		y.Accounts = append(y.Accounts, row)
	}
	return y
}

func usageTotals(in, out, read, write int64) usageTotalsJSON {
	return usageTotalsJSON{InputTokens: in, OutputTokens: out, CacheReadTokens: read, CacheWriteTokens: write, TotalTokens: in + out + read + write}
}

func usageLine(account, kind, model string, in, out, read, write int64) usageLineJSON {
	return usageLineJSON{Account: account, Kind: kind, Model: model, InputTokens: in, OutputTokens: out, CacheReadTokens: read,
		CacheWriteTokens: write, TotalTokens: in + out + read + write}
}

func (a *API) tokenUsageView(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	failRead := func() { fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el gasto.") }
	v := usageViewJSON{Data: []usageLineJSON{}}
	member := a.member(r.Context(), c, p)
	q := r.URL.Query()
	format := q.Get("format")
	if !knownChoice(w, http.StatusBadRequest, "bad_request", "format", format, []string{"csv"}) {
		return
	}
	if format != "" && q.Get("change") != "" {
		fail(w, http.StatusBadRequest, "bad_request", "format solo admite csv, y es del periodo (sin change).")
		return
	}
	if format == "csv" && !member {
		a.membersOnly(w, c, "El gasto cruzado con los cambios es de los miembros del proyecto.")
		return
	}
	if raw := q.Get("change"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 {
			fail(w, http.StatusUnprocessableEntity, "invalid", "change es el número de un @N.")
			return
		}
		v.Change = n
		if !member {
			ok(w, v)
			return
		}
		rows, err := a.d.Q.TokenUsageOfChange(r.Context(), store.TokenUsageOfChangeParams{ProjectID: p.ID, ChangeTx: n})
		if err != nil {
			failRead()
			return
		}
		var in, out, read, write int64
		for _, x := range rows {
			v.Data = append(v.Data, usageLine(x.Handle, x.Kind, x.Model, x.InputTokens, x.OutputTokens, x.CacheReadTokens, x.CacheWriteTokens))
			in, out, read, write = in+x.InputTokens, out+x.OutputTokens, read+x.CacheReadTokens, write+x.CacheWriteTokens
		}
		v.Total = usageTotals(in, out, read, write)
		ok(w, v)
		return
	}
	days := 30
	if raw := q.Get("days"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 366 {
			fail(w, http.StatusUnprocessableEntity, "invalid", "days va de 1 a 366.")
			return
		}
		days = n
	}
	// Hasta pasado mañana: el día lo pone la máquina de quien envía, en su hora.
	now := time.Now().UTC()
	since := pgtype.Date{Time: now.AddDate(0, 0, 1-days), Valid: true}
	until := pgtype.Date{Time: now.AddDate(0, 0, 2), Valid: true}
	var rows []store.TokenUsageSummaryRow
	if member {
		y, err := estadisticas.CargarRinde(r.Context(), a.d.Q, p.ID, since, until)
		if err != nil {
			failRead()
			return
		}
		if format == "csv" {
			estadisticas.ServirRindeCSV(w, org.Slug+"-"+p.Slug+"-"+strconv.Itoa(days)+"d", y, now)
			return
		}
		v.Yield = usageYield(y)
		enPie, err := estadisticas.CargarPie(r.Context(), a.d.Q, p.ID, now)
		if err != nil {
			failRead()
			return
		}
		v.Standing = usageStanding(enPie)
		if rows, err = a.d.Q.TokenUsageSummary(r.Context(), store.TokenUsageSummaryParams{ProjectID: p.ID, Since: since, Until: until}); err != nil {
			failRead()
			return
		}
	}
	t, err := a.d.Q.TokenUsageTotals(r.Context(), store.TokenUsageTotalsParams{ProjectID: p.ID, Since: since, Until: until})
	if err != nil {
		failRead()
		return
	}
	for _, x := range rows {
		v.Data = append(v.Data, usageLine(x.Handle, x.Kind, x.Model, x.InputTokens, x.OutputTokens, x.CacheReadTokens, x.CacheWriteTokens))
	}
	v.Days, v.Since, v.Total = days, since.Time.Format(time.DateOnly), usageTotals(t.InputTokens, t.OutputTokens, t.CacheReadTokens, t.CacheWriteTokens)
	ok(w, v)
}
