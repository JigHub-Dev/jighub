package mcpsrv

// wait_for con for=green, held, queue y plan: las mismas condiciones que «jh esperar verde, retenido, cola y plan»
// (internal/espera). Cada vistazo es la lectura de la API, con sus permisos.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/espera"
	"jighub/internal/jigd"
)

// sightOf pasa a vistazo lo que dijo internal/espera. Lo que escribieron otros queda en detail, que se enseña como datos.
func sightOf(r espera.Resultado) sight {
	v := sight{done: r.Hecho, failed: r.Imposible, pending: r.Falta, since: r.Cursor, reason: r.Motivo}
	if r.Ajeno != "" {
		v.detail = []string{r.Ajeno}
	}
	if v.done != "" && r.Cursor != "" {
		v.done += " Para seguir esperando, since=" + r.Cursor
	}
	return v
}

func (s *session) watchGreen(base string, in waitForInput) lookFunc {
	path := base + "/verification"
	if in.Trunk != "" {
		path += "?trunk=" + url.QueryEscape(in.Trunk)
	}
	return func(ctx context.Context) (sight, error) {
		var x espera.Verificacion
		if err := s.read(ctx, path, &x); err != nil {
			return sight{}, err
		}
		if x.Status == "" {
			return sight{}, errNotUnderstood
		}
		r := espera.Verde(x, in.Change, in.Full)
		for _, rv := range x.Reverts {
			if in.Change != 0 && rv.Tx == in.Change && r.Imposible != "" && in.Trunk == "" {
				r.Imposible += " El registro de la prueba y cómo recuperarlo: why_red con change=" + strconv.FormatUint(in.Change, 10) + "."
			}
		}
		return sightOf(r), nil
	}
}

func (s *session) watchHeld(base, id string, in waitForInput) lookFunc {
	// Cada tronco numera los suyos: sin decir cuál, el principal.
	trunk := in.Trunk
	if trunk == "" {
		trunk = jigd.Principal
	}
	return func(ctx context.Context) (sight, error) {
		all, err := waitListWith[espera.Retencion](ctx, s, base+"/approvals", url.Values{"trunk": {trunk}})
		if err != nil {
			return sight{}, err
		}
		return sightOf(espera.Retenido(all, id)), nil
	}
}

func (s *session) watchQueue(path, since string) (lookFunc, error) {
	if _, _, err := espera.Cola(since, nil); err != nil {
		return nil, fmt.Errorf("«since»: %w", err)
	}
	return func(ctx context.Context) (sight, error) {
		all, err := waitList[espera.EnCola](ctx, s, path)
		if err != nil {
			return sight{}, err
		}
		r, free, err := espera.Cola(since, all)
		if err != nil {
			return sight{}, err
		}
		since = r.Cursor
		v := sightOf(r)
		for _, x := range free {
			needs := ""
			if len(x.Needs) > 0 {
				needs = "pide " + strings.Join(x.Needs, ", ")
			}
			v.detail = append(v.detail, dotted("#"+strconv.Itoa(x.Number), x.Priority, needs, x.Title))
		}
		if v.done != "" {
			v.detail = append(v.detail, "Toma la tuya con take_issue.")
		}
		return v, nil
	}, nil
}

func (s *session) watchPlan(path, since string) (lookFunc, error) {
	if _, err := espera.Avance(since, espera.Plan{}); err != nil {
		return nil, fmt.Errorf("«since»: %w", err)
	}
	return func(ctx context.Context) (sight, error) {
		var x espera.Plan
		if err := s.read(ctx, path, &x); err != nil {
			return sight{}, err
		}
		if x.Number == 0 {
			return sight{}, errNotUnderstood
		}
		r, err := espera.Avance(since, x)
		if err != nil {
			return sight{}, err
		}
		since = r.Cursor
		return sightOf(r), nil
	}, nil
}

func (s *session) watchIssue(path string) lookFunc {
	return func(ctx context.Context) (sight, error) {
		var x espera.UnIssue
		if err := s.read(ctx, path+"?limit=1", &x); err != nil {
			return sight{}, err
		}
		if x.Number == 0 {
			return sight{}, errNotUnderstood
		}
		return sightOf(espera.Cierre(x)), nil
	}
}

// watchIssueComment espera un comentario nuevo en el issue. since es «c» y cuántos había al empezar.
func (s *session) watchIssueComment(path, since string) (lookFunc, error) {
	before := -1
	if since != "" {
		n, err := strconv.Atoi(strings.TrimPrefix(since, "c"))
		if err != nil || n < 0 || !strings.HasPrefix(since, "c") {
			return nil, errors.New("«since» es el que devolvió la llamada anterior, tal cual")
		}
		before = n
	}
	return func(ctx context.Context) (sight, error) {
		var x espera.UnIssue
		if err := s.read(ctx, path+"?limit=1", &x); err != nil {
			return sight{}, err
		}
		if x.Number == 0 {
			return sight{}, errNotUnderstood
		}
		if before < 0 {
			before = x.Comments
		}
		v := sightOf(espera.Comentario(x, before))
		v.since = "c" + strconv.Itoa(before)
		return v, nil
	}, nil
}
