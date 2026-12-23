package mcpsrv

// wait_for con for=marker es «jh esperar marcador»: aguarda a que un marcador se mueva. «since» lleva el @N en que estaba.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/espera"
)

// watchMarker mira un marcador; base es la del proyecto en la API y el nombre llega en «tag».
func (s *session) watchMarker(base string, in waitForInput) (lookFunc, error) {
	name := strings.TrimPrefix(strings.TrimSpace(in.Tag), "@")
	if name == "" || name == "." || name == ".." {
		return nil, errors.New("con for=marker, «tag» es el nombre del marcador")
	}
	path := base + "/markers/" + url.PathEscape(name) + "/history"
	if in.Trunk != "" {
		path += "?" + url.Values{"trunk": {in.Trunk}}.Encode()
	}
	var from uint64
	seen := false
	if in.Since != "" {
		n, err := strconv.ParseUint(strings.TrimPrefix(in.Since, "m:"), 10, 64)
		if err != nil || !strings.HasPrefix(in.Since, "m:") {
			return nil, errors.New("«since» es el que devolvió la llamada anterior, tal cual")
		}
		from, seen = n, true
	}
	return func(ctx context.Context) (sight, error) {
		var x espera.Marcador
		if err := s.read(ctx, path, &x); err != nil {
			return sight{}, err
		}
		if x.Name == "" {
			return sight{}, errNotUnderstood
		}
		if !seen {
			from, seen = x.Tx, true
		}
		r, why := espera.Movido(x, from)
		v := sight{done: r.Hecho, failed: r.Imposible, pending: r.Falta, since: fmt.Sprintf("m:%d", from), reason: why}
		if r.Ajeno != "" {
			v.detail = []string{r.Ajeno}
		}
		return v, nil
	}, nil
}
