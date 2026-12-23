package mcpsrv

// check_deploy: preguntar antes de pedir un despliegue.

import (
	"context"
	"net/url"
	"strconv"
)

type checkDeployInput struct {
	Project     string `json:"project" jsonschema:"org/proyecto"`
	Environment string `json:"environment" jsonschema:"nombre del entorno"`
	Change      uint64 `json:"change,omitempty" jsonschema:"el N de @N que se desplegaría (o release)"`
	Release     string `json:"release,omitempty" jsonschema:"en vez de change, la etiqueta de una versión publicada o latest"`
	textInput
}

func (s *session) checkDeploy(ctx context.Context, in checkDeployInput) (string, error) {
	path, err := s.environmentPath(in.Project, in.Environment)
	if err != nil {
		return "", err
	}
	var v struct {
		Tx        uint64   `json:"tx"`
		Accepted  bool     `json:"accepted"`
		Refused   []string `json:"refused"`
		Approvals int      `json:"approvals_required"`
		Waiting   string   `json:"waiting"`
		Retires   bool     `json:"retires"`
	}
	q := url.Values{}
	if in.Change > 0 {
		q.Set("tx", strconv.FormatUint(in.Change, 10))
	}
	if in.Release != "" {
		q.Set("release", in.Release)
	}
	if err := s.get(ctx, path+"/check?"+q.Encode(), &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if v.Accepted {
		t.line("El pedido de @%d se admitiría.", v.Tx)
	} else {
		t.line("El pedido de @%d se negaría:", v.Tx)
		for _, why := range v.Refused {
			t.line("- %s", t.inline(why, 600))
		}
	}
	if v.Retires {
		t.line("Es anterior a lo puesto: retira cambios y lo decide una persona.")
	}
	if v.Approvals > 0 {
		t.line("Hacen falta %d vistos buenos de personas, en la web.", v.Approvals)
	}
	if v.Waiting != "" {
		t.line("%s", t.inline(v.Waiting, 600))
	}
	return t.finish(), nil
}
