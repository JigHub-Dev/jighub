package mcpsrv

// Las esperas de wait_for para lo que jighub hace en segundo plano: los archivos de una versión, las exportaciones y las
// importaciones de issues. «Cumplido» y «No se cumplirá» siguen a las órdenes de «jh» que ya aguardan una exportación o un
// archivo de issues (internal/terminal/exportar_org_proyectos.go e importar_org.go).

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/espera"
)

// watchBackground da cómo mirar cada uno de esos casos; base es la del proyecto en la API.
func (s *session) watchBackground(base string, in waitForInput) (lookFunc, error) {
	switch in.For {
	case "release":
		path, err := releasePath(in.Project, in.Tag)
		if err != nil {
			return nil, err
		}
		return s.watchReleaseFiles(path), nil
	case "issue_import":
		id := "latest"
		if strings.TrimSpace(in.ID) != "" {
			var err error
			if id, err = segment(in.ID, "id"); err != nil {
				return nil, err
			}
		}
		return s.watchSourceImport(base + "/issue-source-imports/" + id), nil
	}
	id, err := uuid.Parse(strings.TrimSpace(in.ID))
	if err != nil {
		return nil, fmt.Errorf("con for=%s, «id» es el que dio la herramienta que lo pidió", in.For)
	}
	switch in.For {
	case "export":
		return s.watchExportFile(base + "/exports/" + id.String()), nil
	case "issue_export":
		return s.watchExportFile(base + "/issue-exports/" + id.String()), nil
	case "issue_archive":
		return s.watchIssueArchive(base + "/issue-imports/" + id.String()), nil
	}
	return nil, errors.New("«for» no se reconoce")
}

// watchReleaseFiles aguarda a que una versión esté publicada con sus tar.gz y zip: la recién publicada (publish_release,
// rebuild_release) y el borrador programado. Lo decide internal/espera.
func (s *session) watchReleaseFiles(path string) lookFunc {
	return func(ctx context.Context) (sight, error) {
		var x espera.Version
		if err := s.read(ctx, path, &x); err != nil {
			return sight{}, err
		}
		if x.State == "" {
			return sight{}, errNotUnderstood
		}
		r, why := espera.Publicacion(x)
		v := sight{done: r.Hecho, failed: r.Imposible, pending: r.Falta, reason: why}
		if r.Ajeno != "" {
			v.detail = []string{r.Ajeno}
		}
		if x.State == "draft" && r.Falta != "" {
			now := s.d.clock
			if now == nil {
				now = time.Now
			}
			v.pace = espera.HastaPublicar(x.PublishAt, now(), waitPace)
		}
		return v, nil
	}
}

// watchExportFile vale para la exportación del proyecto y para la de issues: comparten estados.
func (s *session) watchExportFile(path string) lookFunc {
	return func(ctx context.Context) (sight, error) {
		var x struct {
			State string `json:"state"`
			Error string `json:"error"`
		}
		if err := s.read(ctx, path, &x); err != nil {
			return sight{}, err
		}
		var v sight
		switch x.State {
		case "":
			return sight{}, errNotUnderstood
		case "queued", "running":
			v.pending = "que se termine de preparar la exportación"
		case "ready":
			v.done, v.reason = "la exportación está lista; el archivo se baja con jh.", espera.MotivoExportada
		default:
			v.failed, v.reason = "la exportación quedó "+enClaraF(x.State)+".", espera.MotivoExportacionMal
			if x.Error != "" {
				v.detail = append(v.detail, x.Error)
			}
		}
		return v, nil
	}
}

// watchIssueArchive aguarda la comprobación de un zip subido y, después de confirmarlo, la importación.
func (s *session) watchIssueArchive(path string) lookFunc {
	return func(ctx context.Context) (sight, error) {
		var x struct {
			State    string `json:"state"`
			Error    string `json:"error"`
			Issues   int    `json:"issues"`
			Comments int    `json:"comments"`
		}
		if err := s.read(ctx, path, &x); err != nil {
			return sight{}, err
		}
		var v sight
		switch x.State {
		case "":
			return sight{}, errNotUnderstood
		case "uploaded":
			v.pending = "que se compruebe el archivo"
		case "checked":
			v.done = fmt.Sprintf("el archivo está comprobado (%d issues y %d comentarios); no escribe nada hasta confirm_issue_archive.", x.Issues, x.Comments)
			v.reason = espera.MotivoComprobado
		case "confirmed":
			v.pending = "que termine la importación"
		case "done":
			v.done, v.reason = fmt.Sprintf("la importación terminó: %d issues y %d comentarios.", x.Issues, x.Comments), espera.MotivoImportada
		default:
			v.failed, v.reason = "el archivo quedó "+enClaraF(x.State)+".", espera.MotivoImportacionMal
			if x.Error != "" {
				v.detail = append(v.detail, x.Error)
			}
		}
		return v, nil
	}
}

// watchSourceImport aguarda una importación de issues de import_issues.
func (s *session) watchSourceImport(path string) lookFunc {
	return func(ctx context.Context) (sight, error) {
		var x struct {
			State   string `json:"state"`
			Total   int    `json:"total"`
			Created int    `json:"created"`
			Failed  int    `json:"failed"`
			Message string `json:"message"`
		}
		if err := s.read(ctx, path, &x); err != nil {
			return sight{}, err
		}
		var v sight
		switch x.State {
		case "":
			return sight{}, errNotUnderstood
		case "running":
			v.pending = fmt.Sprintf("que termine la importación (van %d issues nuevos)", x.Created)
			return v, nil
		case "done":
			v.done = fmt.Sprintf("la importación terminó: %d issues nuevos y %d fallidos. El detalle, con get_issue_import.", x.Created, x.Failed)
			v.reason = espera.MotivoImportada
		case "rate_limited":
			v.reason = espera.MotivoImportacionMal
			v.failed = "el origen cortó por su límite de peticiones; hay que volver a pedir la importación más tarde."
		default:
			v.failed, v.reason = "la importación no terminó bien. El detalle, con get_issue_import.", espera.MotivoImportacionMal
		}
		if x.Message != "" {
			v.detail = append(v.detail, x.Message)
		}
		return v, nil
	}
}
