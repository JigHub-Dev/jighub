package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

// search_symbols sin project: dónde está definido un nombre en todos los proyectos. Es GET /api/v1/search/symbols.

func (s *session) searchSymbolsEverywhere(ctx context.Context, query string, in searchSymbolsInput) (string, error) {
	if in.Change > 0 || in.Trunk != "" || in.Limit > 0 {
		return "", errors.New("change, trunk y limit piden «project»")
	}
	q := url.Values{"q": {query}}
	for key, v := range map[string]string{"kind": in.Kind, "lang": in.Lang, "org": strings.TrimSpace(in.Org), "after": in.After} {
		if v != "" {
			q.Set(key, v)
		}
	}
	if in.Prefix {
		q.Set("match", "prefix")
	}
	var d struct {
		Symbols []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Tx      uint64 `json:"tx"`
			symbolItem
		} `json:"symbols"`
		More       bool `json:"more"`
		Searched   int  `json:"searched"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Reason  string `json:"reason"`
		} `json:"unsearched"`
		Stopped string `json:"stopped"`
		Next    string `json:"next"`
	}
	if err := s.get(ctx, "/api/v1/search/symbols?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Symbols) == 0 {
		t.line("Ninguna definición coincide en los %d proyectos mirados.", d.Searched)
	} else {
		t.line("%d definiciones (%d proyectos mirados):", len(d.Symbols), d.Searched)
		t.open()
		for _, x := range d.Symbols {
			t.line("%s/%s @%d", t.inline(x.Org, 80), t.inline(x.Project, 80), x.Tx)
			t.symbolLine(x.symbolItem, true)
		}
		t.close()
	}
	if d.More {
		t.line("(algún proyecto tenía más: repite con su «project»)")
	}
	if len(d.Unsearched) > 0 {
		t.line("Sin mirar:")
		for _, x := range d.Unsearched {
			t.line("- %s/%s: %s", x.Org, x.Project, x.Reason)
		}
	}
	if d.Stopped != "" {
		t.line("No se llegó a todos los proyectos.")
	}
	if d.Next != "" {
		t.line("Quedan proyectos: repite la llamada con after=%q.", d.Next)
	}
	return t.finish(), nil
}
