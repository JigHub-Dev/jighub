package mcpsrv

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Gasto de tokens: lo que dice la API (/api/v1/projects/{org}/{project}/token-usage), que es quien valida y da permiso.

func registerTokenUsage(srv *mcp.Server, s *session) {
	add(srv, "get_token_usage", "Ver gasto de tokens", "Gasto de tokens anotado en un proyecto (periodo o un @N) y, para miembros, por autor, modelo y rendimiento. Con csv, en CSV.", true, s.getTokenUsage)
	add(srv, "report_token_usage", "Anotar gasto de tokens", "Anota en un proyecto cuántos tokens gastaste (solo cifras, nunca textos ni rutas). Es voluntario. Repetir una `key` reemplaza sus cifras, no las suma; un agente no puede rebajarlas.", false, s.reportTokenUsage)
	add(srv, "delete_token_usage", "Borrar gasto de tokens", "Borra el gasto que enviaste a un proyecto: una `key`, o todo lo tuyo si no das ninguna. Lo hace una persona.", false, s.deleteTokenUsage)
	registerTokenBudget(srv, s) // tools_presupuesto.go
}

type getTokenUsageIn struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Days    int    `json:"days,omitempty" jsonschema:"cuántos días, contando hoy; por omisión 30"`
	Change  int64  `json:"change,omitempty" jsonschema:"solo lo de ese @N"`
	CSV     bool   `json:"csv,omitempty" jsonschema:"cuánto rindió el periodo, en CSV (solo miembros; sin change)"`
	textInput
	restInput // corte.go
}

type tokenYieldRow struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Changes  int    `json:"changes"`
	Reverted int    `json:"reverted"`
	Tokens   int64  `json:"tokens"`
	Median   int64  `json:"median_tokens_per_change"`
	Undone   int64  `json:"reverted_tokens"`
	Other    int64  `json:"other_change_tokens"`
	Without  int64  `json:"unassigned_tokens"`
}

type tokenStandingSpan struct {
	Measured int  `json:"measured"`
	Standing int  `json:"standing"`
	FewData  bool `json:"few_data"`
}

func (p tokenStandingSpan) text(days int) string {
	if p.Measured == 0 {
		return fmt.Sprintf("a los %d días: aún ninguno los cumplió", days)
	}
	s := fmt.Sprintf("a los %d días: %d de %d en pie", days, p.Standing, p.Measured)
	if p.FewData {
		s += " (pocos datos)"
	}
	return s
}

type tokenStandingRow struct {
	Account string            `json:"account"`
	Changes int               `json:"changes"`
	Tokens  int64             `json:"declared_tokens"`
	After7  tokenStandingSpan `json:"after_7_days"`
	After30 tokenStandingSpan `json:"after_30_days"`
}

// share es qué tanto por ciento de lo declarado en la fila no tiene @N.
func (r tokenYieldRow) share() float64 {
	if all := r.Tokens + r.Other + r.Without; all > 0 {
		return float64(r.Without) * 100 / float64(all)
	}
	return 0
}

func (s *session) getTokenUsage(ctx context.Context, in getTokenUsageIn) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.Days > 0 {
		q.Set("days", strconv.Itoa(in.Days))
	}
	if in.Change > 0 {
		q.Set("change", strconv.FormatInt(in.Change, 10))
	}
	path += "/token-usage"
	if in.CSV {
		q.Set("format", "csv")
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	if in.CSV {
		return s.cuttableFile(ctx, path, statsCSVMax, "el archivo", "pide menos días")
	}
	var out struct {
		Total struct {
			Total int64 `json:"total_tokens"`
		} `json:"total"`
		Data []struct {
			Account string `json:"account"`
			Kind    string `json:"kind"`
			Model   string `json:"model"`
			Input   int64  `json:"input_tokens"`
			Output  int64  `json:"output_tokens"`
			Read    int64  `json:"cache_read_tokens"`
			Write   int64  `json:"cache_write_tokens"`
			Total   int64  `json:"total_tokens"`
		} `json:"data"`
		Yield *struct {
			Total     tokenYieldRow   `json:"total"`
			Models    []tokenYieldRow `json:"models"`
			Accounts  []tokenYieldRow `json:"accounts"`
			Truncated bool            `json:"truncated"`
		} `json:"yield"`
		Standing *struct {
			Days      int                `json:"window_days"`
			Agents    []tokenStandingRow `json:"agents"`
			Truncated bool               `json:"truncated"`
		} `json:"standing"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Total: %d tokens.", out.Total.Total)
	for _, x := range out.Data {
		t.line("%s (%s) %s: %d (entrada %d, salida %d, caché leída %d, escrita %d)", x.Account, x.Kind, x.Model, x.Total, x.Input, x.Output, x.Read, x.Write)
	}
	if y := out.Yield; y != nil {
		row := func(what string, r tokenYieldRow) {
			t.line("%s: %d cambios entrados, %d tokens en ellos (mediana %d por cambio), %d revertidos (%d tokens), %d con otro @N, %d sin @N (%.1f %%).",
				what, r.Changes, r.Tokens, r.Median, r.Reverted, r.Undone, r.Other, r.Without, r.share())
		}
		t.line("Cuánto rinde (lo declarado, no una medida: puede faltar gasto y el @N lo pone quien envía):")
		row("Total", y.Total)
		for _, r := range y.Models {
			row("Modelo "+r.Name, r)
		}
		for _, r := range y.Accounts {
			row("Enviado por "+r.Name+" ("+r.Kind+")", r)
		}
		if y.Truncated {
			t.line("Hay demasiado gasto para sumarlo entero: pide menos días.")
		}
	}
	if st := out.Standing; st != nil && len(st.Agents) > 0 {
		t.line("Qué sigue en pie de cada agente (últimos %d días; en orden alfabético, no es una clasificación):", st.Days)
		for _, a := range st.Agents {
			t.line("%s: %d tokens declarados, %d cambios entrados; %s; %s.", a.Account, a.Tokens, a.Changes, a.After7.text(7), a.After30.text(30))
		}
		if st.Truncated {
			t.line("Hay demasiados cambios: solo cuentan los más recientes.")
		}
	}
	return t.finish(), nil
}

type tokenUsageEntry struct {
	Key              string `json:"key" jsonschema:"clave que no repitas para otra cosa; hasta 120 caracteres de A-Z a-z 0-9 . _ : / -"`
	Day              string `json:"day" jsonschema:"AAAA-MM-DD"`
	Model            string `json:"model"`
	InputTokens      int64  `json:"input_tokens,omitempty"`
	OutputTokens     int64  `json:"output_tokens,omitempty"`
	CacheReadTokens  int64  `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int64  `json:"cache_write_tokens,omitempty"`
	Change           int64  `json:"change,omitempty" jsonschema:"el @N en que se gastó, si lo sabes"`
	Proposal         int64  `json:"proposal,omitempty"`
	Task             string `json:"task,omitempty" jsonschema:"identificador corto de la tarea, sin espacios ni /"`
}

type reportTokenUsageIn struct {
	Project string            `json:"project" jsonschema:"org/proyecto"`
	Entries []tokenUsageEntry `json:"entries" jsonschema:"de 1 a 500"`
}

func (s *session) reportTokenUsage(ctx context.Context, in reportTokenUsageIn) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	// Sin @N o sin propuesta no se manda el campo: un cero no es un número de cambio.
	entries := make([]map[string]any, 0, len(in.Entries))
	for _, e := range in.Entries {
		m := map[string]any{"key": e.Key, "day": e.Day, "model": e.Model, "input_tokens": e.InputTokens, "output_tokens": e.OutputTokens,
			"cache_read_tokens": e.CacheReadTokens, "cache_write_tokens": e.CacheWriteTokens}
		if e.Change != 0 {
			m["change"] = e.Change
		}
		if e.Proposal != 0 {
			m["proposal"] = e.Proposal
		}
		if e.Task != "" {
			m["task"] = e.Task
		}
		entries = append(entries, m)
	}
	var out struct {
		Accepted int `json:"accepted"`
	}
	if err := s.post(ctx, path+"/token-usage", map[string]any{"entries": entries}, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line(s.dice("Anotadas %d entradas."), out.Accepted)
	return t.finish(), nil
}

type deleteTokenUsageIn struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Key     string `json:"key,omitempty" jsonschema:"solo esa clave; vacía, todo lo que enviaste"`
}

func (s *session) deleteTokenUsage(ctx context.Context, in deleteTokenUsageIn) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path += "/token-usage"
	if in.Key != "" {
		path += "?" + url.Values{"key": {in.Key}}.Encode()
	}
	var out struct {
		Deleted int `json:"deleted"`
	}
	if err := s.call(ctx, http.MethodDelete, path, nil, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line(s.dice("Borradas %d entradas."), out.Deleted)
	return t.finish(), nil
}
