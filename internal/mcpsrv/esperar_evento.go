package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/espera"
	"jighub/internal/webhooks"
)

// wait_for con for=event es «jh esperar evento»: aguarda algo nuevo en GET …/events. «since» lleva el cursor, así que entre
// una llamada y la siguiente no se pierde nada; tras «Cumplido» sirve para seguir esperando.

const eventPage = 100

// eventTypes son los tipos que puede traer GET …/events.
func eventTypes() []string {
	var out []string
	for _, kind := range webhooks.FeedKinds(true) {
		if typ, ok := webhooks.TypeOfEventKind(kind); ok && !slices.Contains(out, typ) {
			out = append(out, typ)
		}
	}
	slices.Sort(out)
	return out
}

// wantedEvents lee «types»; vacío es cualquiera. Uno que no llega nunca se dice, en vez de esperarlo.
func wantedEvents(raw string) ([]string, error) {
	known := eventTypes()
	var out []string
	for _, t := range strings.Split(raw, ",") {
		if t = strings.TrimSpace(t); t == "" {
			continue
		}
		prefix, wild := strings.CutSuffix(t, "*")
		found := slices.ContainsFunc(known, func(k string) bool {
			if wild {
				return strings.HasSuffix(prefix, ".") && strings.HasPrefix(k, prefix)
			}
			return k == t
		})
		if !found {
			return nil, fmt.Errorf("«%s» no es un tipo que se pueda esperar. Son: %s", t, strings.Join(known, ", "))
		}
		out = append(out, t)
	}
	return out, nil
}

func wantsEvent(want []string, typ string) bool {
	return len(want) == 0 || slices.ContainsFunc(want, func(t string) bool {
		if prefix, wild := strings.CutSuffix(t, "*"); wild {
			return strings.HasPrefix(typ, prefix)
		}
		return t == typ
	})
}

func (s *session) watchEvents(path string, in waitForInput) (lookFunc, error) {
	want, err := wantedEvents(in.Types)
	if err != nil {
		return nil, err
	}
	cursor := ""
	if in.Since != "" {
		c, ok := strings.CutPrefix(in.Since, "e:")
		if !ok || c == "" {
			return nil, errors.New("«since» es el que devolvió la llamada anterior, tal cual")
		}
		cursor = c
	}
	pending := "un evento nuevo"
	if len(want) > 0 {
		pending = "un evento " + strings.Join(want, " o ")
	}
	return func(ctx context.Context) (sight, error) {
		q := url.Values{"limit": {strconv.Itoa(eventPage)}}
		if cursor == "" {
			q.Set("start", "now")
		} else {
			q.Set("cursor", cursor)
		}
		var got page[struct {
			ID    int64  `json:"id"`
			Type  string `json:"type"`
			Actor string `json:"actor"`
			Tx    *int64 `json:"tx"`
			Data  struct {
				URL     string `json:"url"`
				Number  int64  `json:"number"`
				Page    int64  `json:"page"`
				Name    string `json:"name"`
				Limit   string `json:"limit"`
				Until   string `json:"until"`
				Subject struct {
					Kind string `json:"kind"`
					Key  string `json:"key"`
				} `json:"subject"`
			} `json:"data"`
		}]
		if err := s.read(ctx, path+"?"+q.Encode(), &got); err != nil {
			return sight{}, err
		}
		if got.Next == "" {
			return sight{}, errNotUnderstood
		}
		cursor = got.Next
		v := sight{since: "e:" + cursor, pending: pending}
		found := 0
		for _, e := range got.Data {
			if !wantsEvent(want, e.Type) {
				continue
			}
			found++
			var about []string
			if e.Data.Number > 0 {
				about = append(about, "#"+strconv.FormatInt(e.Data.Number, 10))
			}
			if e.Tx != nil {
				about = append(about, "@"+strconv.FormatInt(*e.Tx, 10))
			}
			if e.Data.Subject.Kind != "" {
				about = append(about, e.Data.Subject.Kind+" "+e.Data.Subject.Key)
			}
			if e.Data.Page > 0 {
				about = append(about, "página "+strconv.FormatInt(e.Data.Page, 10))
			}
			if e.Data.Limit != "" {
				about = append(about, e.Data.Limit+" hasta "+e.Data.Until)
			}
			actor := ""
			if e.Actor != "" {
				actor = "@" + e.Actor
			}
			v.detail = append(v.detail, dotted(append(append([]string{e.Type, actor}, about...), e.Data.Name, e.Data.URL)...))
		}
		switch {
		case found > 0:
			v.done, v.reason = fmt.Sprintf("hay %d eventos (abajo). Para seguir esperando, since=%s", found, v.since), espera.MotivoEvento
		case len(got.Data) >= eventPage:
			v.pace = time.Second // queda más por leer
		}
		return v, nil
	}, nil
}
