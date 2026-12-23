package mcpsrv

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxCreditsOut es cuánto del archivo de créditos cabe en una respuesta.
const maxCreditsOut = 200000

type creditsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
	restInput // corte.go
}

func registerCreditsFile(srv *mcp.Server, s *session) {
	add(srv, "project_credits", "Créditos del proyecto", "El archivo de créditos en Markdown: quién contribuye desde siempre, con la ayuda reconocida a mano y los avisos de seguridad publicados. Por orden alfabético y sin cifras.", true, s.projectCredits)
}

func (s *session) projectCredits(ctx context.Context, in creditsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	data, _, size, err := s.download(ctx, base+"/credits", maxCreditsOut)
	if err != nil {
		return "", err
	}
	if size > maxCreditsOut {
		return "", errTooLong("el archivo de créditos", maxCreditsOut, "descárgalo en la web o con `jh proyecto creditos`")
	}
	t := newText(ctx, in.textInput)
	t.open()
	t.code(string(data), maxCreditsOut)
	t.close()
	return t.finish(), nil
}
