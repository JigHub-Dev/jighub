package mcpsrv

// `my_consumption`: cuánto se lleva de cada tope, cuánto queda y cuándo se libera (GET …/consumption), con los permisos de
// quien pregunta.

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerConsumption(srv *mcp.Server, s *session) {
	add(srv, "my_consumption", "Tu consumo de los topes", "Cuánto llevas y te queda de cada tope y cuándo se libera: los de tu cuenta, los de un proyecto (project) o los de una organización (org, solo quien la dirige). Úsala ante un 429 o 409 por tope.", true, s.myConsumption)
}

type myConsumptionIn struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto: los topes que te tocan en él"`
	Org     string `json:"org,omitempty" jsonschema:"organización: lo que cuenta contra ella (solo quienes la dirigen)"`
}

func (s *session) myConsumption(ctx context.Context, in myConsumptionIn) (string, error) {
	path := "/api/v1/user/consumption"
	switch {
	case in.Project != "" && in.Org != "":
		return "", errors.New("pide «project» o «org», no los dos")
	case in.Project != "":
		base, err := projectPath(in.Project)
		if err != nil {
			return "", err
		}
		path = base + "/consumption"
	case in.Org != "":
		base, err := orgPath(in.Org)
		if err != nil {
			return "", err
		}
		path = base + "/consumption"
	}
	var d struct {
		CountsAgainst string `json:"counts_against"`
		Partial       bool   `json:"partial"`
		Data          []struct {
			Label     string     `json:"label"`
			Limit     int64      `json:"limit"`
			Used      int64      `json:"used"`
			Remaining int64      `json:"remaining"`
			Unit      string     `json:"unit"`
			FreesAt   *time.Time `json:"frees_at"`
			Frees     string     `json:"frees"`
		} `json:"data"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	switch d.CountsAgainst {
	case "your_responsible":
		t.line("Cuenta contra la cuenta de quien responde por ti: lo comparten sus tokens y sus agentes.")
	case "organization":
		t.line("Cuenta contra la organización responsable: lo comparten sus agentes.")
	}
	if len(d.Data) == 0 {
		t.line("No hay ningún tope que te toque aquí.")
	}
	for _, c := range d.Data {
		n := func(v int64) string {
			if c.Unit != "" {
				return strconv.FormatInt(v, 10) + " " + c.Unit
			}
			return strconv.FormatInt(v, 10)
		}
		line := t.inline(c.Label, 200) + ": "
		switch {
		case c.Limit <= 0:
			line += n(c.Used) + " (sin tope)"
		case c.Used >= c.Limit:
			line += n(c.Used) + " de " + n(c.Limit) + ", no queda"
		default:
			line += n(c.Used) + " de " + n(c.Limit) + ", quedan " + n(c.Remaining)
		}
		switch {
		case c.FreesAt != nil && c.Limit > 0 && c.Used >= c.Limit:
			line += "; vuelve a haber sitio " + c.FreesAt.Format(time.RFC3339)
		case c.FreesAt != nil:
			line += "; lo primero se libera " + c.FreesAt.Format(time.RFC3339)
		case c.Frees != "" && c.Limit > 0 && c.Used >= c.Limit:
			line += ". " + t.inline(c.Frees, 300)
		}
		t.line("- %s", line)
	}
	if d.Partial {
		t.line("Faltan los topes de la cuenta (agentes, invitaciones, espacio): piden un token con user.read y sin acotar.")
	}
	return t.finish(), nil
}
