package mcpsrv

// incidents con report: el informe en Markdown de un incidente (GET …/incidents/{id}/report), como `jh incidente informe`.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
)

// incidentReportMax es lo más que se devuelve del informe.
const incidentReportMax = 48 << 10

func (s *session) incidentReport(ctx context.Context, t *text, base string, in incidentsInput) (string, error) {
	if in.ID <= 0 || in.Metrics {
		return "", errors.New("«report» va con «id», sin metrics")
	}
	path := base + "/incidents/" + strconv.FormatInt(in.ID, 10) + "/report"
	if in.Trunk != "" {
		path += "?" + url.Values{"trunk": {in.Trunk}}.Encode()
	}
	data, _, size, err := s.download(ctx, path, incidentReportMax)
	if err != nil {
		return "", err
	}
	if size > incidentReportMax {
		return "", errTooLong("el informe", incidentReportMax, "léelo con incidents, sin report")
	}
	t.open() // lleva las notas y los motivos que escribieron otros
	t.code(string(data), incidentReportMax)
	t.close()
	return t.finish(), nil
}
