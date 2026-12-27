package mcpsrv

// Los reportes de seguridad privados de un proyecto (…/security-reports): leerlos y escribir en uno, como
// `jh reporte-seguridad`. Aceptar, descartar, publicar el aviso, retirarlo y borrar quedan para una persona; reportar, la
// API solo lo admite de personas. Todo lo escrito es texto ajeno.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type securityReportsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	cursorInput
	textInput
}

type securityReportRef struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"el identificador que da list_security_reports"`
	textInput
	restInput // corte.go
}

type securityReplyInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"el identificador que da list_security_reports"`
	Body    string `json:"body" jsonschema:"el mensaje, en Markdown"`
}

type securityReport struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	Private  bool   `json:"private"`
	Reporter string `json:"reporter"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Affected string `json:"affected"`
	Note     string `json:"state_note"`
	Advisory *struct {
		Title    string `json:"title"`
		Body     string `json:"body"`
		Affected string `json:"affected"`
		FixedTx  int64  `json:"fixed_tx"`
	} `json:"advisory"`
	Messages []struct {
		Author string `json:"author"`
		Body   string `json:"body"`
	} `json:"messages"`
}

func registerSecurityReports(srv *mcp.Server, s *session) {
	add(srv, "list_security_reports", "Reportes de seguridad", "Los reportes de seguridad de un proyecto y sus avisos publicados. Los privados solo los ve un token con project.security_reports: los tuyos y, si mantienes, todos.", true, s.listSecurityReports)
	add(srv, "get_security_report", "Un reporte de seguridad", "Un reporte entero, con su conversación y el aviso si se publicó. Es confidencial mientras sea privado: no copies su contenido en issues, propuestas ni motivos de cambios.", true, s.getSecurityReport)
	add(srv, "reply_security_report", "Escribir en un reporte de seguridad", "Escribe en la conversación privada de un reporte. Lo leen quien reportó y quienes mantienen. Pide project.security_reports. Aceptarlo, descartarlo o publicar el aviso lo hace una persona.", false, s.replySecurityReport)
}

func securityReportPath(project, id string) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	u, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return "", errors.New("«id» es el identificador que da list_security_reports")
	}
	return base + "/security-reports/" + u.String(), nil
}

func (s *session) listSecurityReports(ctx context.Context, in securityReportsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d page[securityReport]
	if err := s.get(ctx, withCursor(base+"/security-reports", in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("No hay reportes que puedas ver.")
		return t.finish(), nil
	}
	t.open()
	for _, r := range d.Data {
		title := r.Title
		if title == "" && r.Advisory != nil {
			title = r.Advisory.Title
		}
		line := "- " + t.inline(title, 160) + " · " + t.inline(enClaro(r.State), 20)
		if r.Private {
			line += " · privado"
		}
		if r.Reporter != "" {
			line += " · de: " + t.inline(r.Reporter, 80)
		}
		t.line("%s [id %s]", line, t.inline(r.ID, 40))
	}
	t.close()
	d.more(t)
	return t.finish(), nil
}

func (s *session) getSecurityReport(ctx context.Context, in securityReportRef) (string, error) {
	path, err := securityReportPath(in.Project, in.ID)
	if err != nil {
		return "", err
	}
	var r securityReport
	if err := s.get(ctx, path, &r); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.open()
	t.line("%s · %s", t.inline(r.Title, 200), t.inline(enClaro(r.State), 20))
	if r.Reporter != "" {
		t.line("De: %s", t.inline(r.Reporter, 80))
	}
	if r.Affected != "" {
		t.line("Afecta a: %s", t.inline(r.Affected, 300))
	}
	t.markdown(r.Body, 6000)
	if r.Note != "" {
		t.line("Nota del estado: %s", t.inline(r.Note, 500))
	}
	if a := r.Advisory; a != nil {
		t.line("Aviso publicado: %s · afecta a: %s · corregido en @%d", t.inline(a.Title, 200), t.inline(a.Affected, 300), a.FixedTx)
		t.markdown(a.Body, 4000)
	}
	for _, m := range r.Messages {
		t.line("%s escribió:", t.inline(m.Author, 80))
		t.markdown(m.Body, 2000)
	}
	t.close()
	return t.finish(), nil
}

func (s *session) replySecurityReport(ctx context.Context, in securityReplyInput) (string, error) {
	path, err := securityReportPath(in.Project, in.ID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Body) == "" {
		return "", errors.New("«body» no puede ir vacío")
	}
	if err := s.call(ctx, http.MethodPost, path+"/messages", map[string]any{"body": in.Body}, nil); err != nil {
		return "", err
	}
	return s.dice("Mensaje escrito en el reporte."), nil
}
