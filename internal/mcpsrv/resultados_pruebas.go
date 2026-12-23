package mcpsrv

// Resultados de pruebas en XML JUnit: se envían con `upload_analysis` (kind «junit») y se leen con `test_results`. Todo lo
// decide /api/v1. Nombres, mensajes y salidas los escribió quien envió el informe: van entre las marcas de texto ajeno.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
)

type testResultsInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Change   uint64 `json:"change,omitempty" jsonschema:"las pruebas de este @N"`
	Proposal int    `json:"proposal,omitempty" jsonschema:"en vez de change: las de esta propuesta"`
	Version  int    `json:"version,omitempty" jsonschema:"con proposal: esa versión; sin ella, la actual"`
	View     string `json:"view,omitempty" jsonschema:"flaky (inestables) o slow (más lentas); sin change ni proposal"`
	All      bool   `json:"all,omitempty" jsonschema:"también las que pasaron y las saltadas"`
	Cursor   string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

type testCaseSheet struct {
	Category   string `json:"category"`
	Suite      string `json:"suite"`
	Class      string `json:"class"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	DurationMs int64  `json:"duration_ms"`
	Path       string `json:"path"`
	Line       int    `json:"line"`
	Message    string `json:"message"`
	Detail     string `json:"detail"`
	Contents   int    `json:"contents"` // solo en las inestables
	LastTx     uint64 `json:"last_tx"`
}

// maxTestDetail son las letras de la salida de un fallo que se enseñan.
const maxTestDetail = 600

func (t *text) testCase(x testCaseSheet, first string) {
	name := x.Class
	if name == "" {
		name = x.Suite
	}
	if name != "" {
		name += " › "
	}
	where := ""
	if x.Path != "" {
		where = " " + t.path(x.Path)
		if x.Line > 0 {
			where += ":" + strconv.Itoa(x.Line)
		}
	}
	t.line("- %s %s %s%s", first, t.inline(x.Category, 80), t.inline(name+x.Name, 400), where)
	if x.Message != "" {
		t.line("    %s", t.inline(x.Message, 300))
	}
	if x.Detail != "" {
		t.line("    %s", t.inline(x.Detail, maxTestDetail))
	}
}

func (s *session) testResults(ctx context.Context, in testResultsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	switch {
	case in.View == "flaky":
		var out struct {
			Data []testCaseSheet `json:"data"`
		}
		if err := s.get(ctx, base+"/tests/flaky", &out); err != nil {
			return "", err
		}
		t := newText(ctx, in.textInput)
		if len(out.Data) == 0 {
			t.line("Ninguna prueba ha pasado y fallado sobre el mismo contenido.")
			return t.finish(), nil
		}
		t.open()
		for _, x := range out.Data {
			last := ""
			if x.LastTx > 0 {
				last = ", la última en @" + strconv.FormatUint(x.LastTx, 10)
			}
			t.testCase(x, "inestable (veces: "+strconv.Itoa(x.Contents)+last+")")
		}
		t.close()
		return t.finish(), nil
	case in.View == "slow":
		var out struct {
			Tx   uint64          `json:"tx"`
			Data []testCaseSheet `json:"data"`
		}
		if err := s.get(ctx, base+"/tests/slow", &out); err != nil {
			return "", err
		}
		t := newText(ctx, in.textInput)
		if len(out.Data) == 0 {
			t.line("No hay resultados de pruebas de ningún @N.")
			return t.finish(), nil
		}
		t.line("Las más lentas del @%d:", out.Tx)
		t.open()
		for _, x := range out.Data {
			x.Detail, x.Message = "", ""
			t.testCase(x, strconv.FormatInt(x.DurationMs, 10)+" ms")
		}
		t.close()
		return t.finish(), nil
	case in.View != "":
		return "", errors.New("«view» es flaky o slow")
	}
	var target string
	switch {
	case in.Proposal > 0 && in.Change == 0:
		target = "/proposals/" + strconv.Itoa(in.Proposal)
		if in.Version > 0 {
			q.Set("version", strconv.Itoa(in.Version))
		}
	case in.Proposal == 0 && in.Change > 0:
		target = "/changes/" + strconv.FormatUint(in.Change, 10)
	default:
		return "", errors.New("di «change» o «proposal» (o «view»: flaky o slow)")
	}
	if in.All {
		q.Set("all", "true")
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	path := base + target + "/tests"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out struct {
		Tests   int             `json:"tests"`
		Passed  int             `json:"passed"`
		Failed  int             `json:"failed"`
		Flaky   int             `json:"flaky"`
		Skipped int             `json:"skipped"`
		Data    []testCaseSheet `json:"data"`
		Next    string          `json:"next_cursor"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if out.Tests == 0 {
		t.line("No hay resultados de pruebas.")
		return t.finish(), nil
	}
	t.line("%d pruebas: %d pasan, %d fallan, %d inestables, %d saltadas.", out.Tests, out.Passed, out.Failed, out.Flaky, out.Skipped)
	if len(out.Data) > 0 {
		t.open()
		for _, x := range out.Data {
			t.testCase(x, x.Status)
		}
		t.close()
	}
	if out.Next != "" {
		t.line("Hay más: cursor=%s", out.Next)
	}
	return t.finish(), nil
}

// uploadTests es `upload_analysis` con kind «junit»: path ya trae el destino y la consulta.
func (s *session) uploadTests(ctx context.Context, path, report string) (string, error) {
	var out struct {
		Tests   int    `json:"tests"`
		Failed  int    `json:"failed"`
		Skipped int    `json:"skipped"`
		Omitted int    `json:"omitted"`
		URL     string `json:"url"`
	}
	if err := s.post(ctx, path, rawBody{kind: "application/xml", data: []byte(report)}, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Resultados guardados: %d pruebas, %d fallan, %d saltadas.", out.Tests, out.Failed, out.Skipped)
	if out.Omitted > 0 {
		t.line("%d no se guardaron por el tope.", out.Omitted)
	}
	if out.URL != "" {
		t.line("%s", t.inline(out.URL, 300))
	}
	t.line("test_results enseña las que fallan.")
	return t.finish(), nil
}
