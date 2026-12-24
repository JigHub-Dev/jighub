package mcpsrv

// wait_for con for=path: aguardar a que un cambio del tronco principal toque un archivo o una carpeta. Es lo que tiene un
// agente en lugar de los avisos de ruta, que son de personas. «since» guarda hasta qué @N se miró.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/declarado"
	"jighub/internal/espera"
	"jighub/internal/firmado"
)

func (s *session) watchPath(base string, in waitForInput) (lookFunc, error) {
	rel := strings.Trim(strings.TrimSpace(in.Path), "/")
	var from uint64
	started := false
	if in.Since != "" {
		v, ok := strings.CutPrefix(in.Since, "p:")
		n, err := strconv.ParseUint(v, 10, 64)
		if !ok || err != nil {
			return nil, errors.New("«since» es el que devolvió la llamada anterior, tal cual")
		}
		from, started = n, true
	}
	return func(ctx context.Context) (sight, error) {
		if !started {
			var t struct {
				Tip *uint64 `json:"tip"`
			}
			if err := s.read(ctx, base+"/trunk", &t); err != nil {
				return sight{}, err
			}
			if t.Tip == nil {
				return sight{}, errNotUnderstood
			}
			from, started = *t.Tip, true
		}
		var got page[struct {
			Tx               uint64 `json:"tx"`
			Kind             string `json:"kind"`
			Agent            string `json:"agent"`
			Motive           string `json:"motive"`
			declarado.Campos        // solo en un cambio subido con jig
			firmado.Otros           // en lo unido desde una propuesta
		}]
		if err := s.read(ctx, base+"/changes?"+url.Values{"path": {rel}, "limit": {"20"}}.Encode(), &got); err != nil {
			return sight{}, err
		}
		v := sight{since: "p:" + strconv.FormatUint(from, 10), pending: "un cambio en esa ruta posterior a @" + strconv.FormatUint(from, 10)}
		var last uint64
		for _, c := range got.Data {
			if c.Tx <= from {
				continue
			}
			last = max(last, c.Tx)
			kind := ""
			if c.Kind == "revert" {
				kind = "reversión"
			}
			v.detail = append(v.detail, dotted("@"+strconv.FormatUint(c.Tx, 10)+c.Marcas(), kind, c.Junto(c.Agent), clip(c.Motive, changeLine)))
		}
		if last > 0 {
			v.done = "entraron cambios en esa ruta; para seguir, since=\"p:" + strconv.FormatUint(last, 10) + "\"."
			v.reason = espera.MotivoRutaCambiada
		}
		return v, nil
	}, nil
}
