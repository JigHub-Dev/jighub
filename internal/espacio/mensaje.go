package espacio

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// named es cuántos proyectos se nombran en el aviso.
const named = 3

// enEspanol es el idioma de los avisos que no se piden traducidos: los que dan la API y jig y los que se guardan.
var enEspanol = idioma.Con(context.Background(), string(idioma.ES))

// UploadsRule es lo que hay que saber de una subida que no entró. jig no dice cuándo la suelta: no se promete un plazo.
const UploadsRule = "Lo que se sube cuenta en el espacio del proyecto mientras está en el servidor. Un cambio rechazado puede ocuparlo hasta la siguiente limpieza." // idioma: no (se guarda en avisos)

// UploadsNote dice en español cuánto de lo ocupado son subidas que no entraron. Vacío si no hay o no se sabe.
func UploadsNote(bytes int64) string { return UploadsNoteIn(enEspanol, bytes) }

// UploadsNoteIn es UploadsNote en el idioma de ctx.
func UploadsNoteIn(ctx context.Context, bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	return textos.ProyectoBaseAEspSubidasNota.T(ctx, size(ctx, bytes))
}

// Explain es el aviso de «no queda sitio» para quien lo recibe: cuánto ocupa el dueño del espacio que gasta org, qué proyectos
// pesan más (solo los que viewer puede ver) y cómo salir. need es lo que se quería meter (0: no se sabe). Vacío si ahí no hay
// tope o no se puede leer: quien llama deja entonces su mensaje. Sale en español; la web usa ExplainIn.
func (s *Service) Explain(ctx context.Context, org, viewer uuid.UUID, need int64) string {
	return s.explain(ctx, enEspanol, org, viewer, need)
}

// ExplainIn es Explain en el idioma de ctx.
func (s *Service) ExplainIn(ctx context.Context, org, viewer uuid.UUID, need int64) string {
	return s.explain(ctx, ctx, org, viewer, need)
}

func (s *Service) explain(ctx, en context.Context, org, viewer uuid.UUID, need int64) string {
	if !s.Enforced() {
		return ""
	}
	o, err := s.OwnerOf(ctx, org)
	if err != nil {
		slog.WarnContext(ctx, "espacio: no se pudo explicar el rechazo", "error", err)
		return ""
	}
	ov, err := s.Overview(ctx, o)
	if err != nil {
		slog.WarnContext(ctx, "espacio: no se pudo explicar el rechazo", "error", err)
		return ""
	}
	if ov.installationBinds(need, s.now()) {
		return textos.ProyectoBaseAEspInstalacion.T(en)
	}
	if ov.Limit == nil || ov.global != nil && need > 0 && ov.Used()+need <= *ov.Limit { // al dueño le cabe: no se le culpa
		return ""
	}
	msg := textos.ProyectoBaseAEspSinEspacio.T(en, size(en, ov.Used()), size(en, *ov.Limit))
	if need > 0 {
		msg += textos.ProyectoBaseAEspNecesita.T(en, size(en, need))
	}
	msg += "."
	if note := UploadsNoteIn(en, s.visibleUploads(ctx, ov, viewer)); note != "" {
		msg += " " + note
	}
	if heavy := s.heaviest(ctx, en, ov, viewer); heavy != "" {
		msg += " " + textos.ProyectoBaseAEspLoQuePesa.T(en, heavy)
	}
	if what := quota.UsesText(en, s.usesSeen(ctx, ov.State, viewer)); what != "" {
		msg += " " + what
	}
	return msg + " " + textos.EspacioSigueAbierto.T(en) + " " + textos.ProyectoBaseAEspSubidasRegla.T(en) + " " +
		textos.ProyectoBaseAEspSubirTope.T(en)
}

// sees dice si viewer puede ver el proyecto.
func (s *Service) sees(ctx context.Context, viewer uuid.UUID, p Project) bool {
	row, err := store.New(s.pool).GetProjectByID(rls.WithOrg(ctx, p.OrgID), p.ID)
	return err == nil && s.CanRead != nil && s.CanRead(ctx, viewer, row)
}

// visibleUploads suma las subidas sin entrar de los proyectos que viewer puede ver; las de los demás van solo en el total.
func (s *Service) visibleUploads(ctx context.Context, ov Overview, viewer uuid.UUID) (n int64) {
	for _, p := range ov.Projects {
		if p.Uploads() > 0 && s.sees(ctx, viewer, p) {
			n += p.Uploads()
		}
	}
	return n
}

// heaviest enumera los proyectos que más pesan (código, historial, adjuntos, paquetes y ejecuciones) y cuenta aparte los que
// viewer no puede ver.
func (s *Service) heaviest(ctx, en context.Context, ov Overview, viewer uuid.UUID) string {
	weight := map[uuid.UUID]int64{}
	for _, p := range ov.Projects {
		weight[p.ID] += p.Bytes
	}
	for _, r := range ov.Releases {
		weight[r.ProjectID] += r.Bytes
	}
	for _, k := range ov.Packages {
		weight[k.ProjectID] += k.Bytes
	}
	for _, r := range ov.Runs {
		weight[r.ProjectID] += r.Bytes
	}
	projects := slices.Clone(ov.Projects)
	slices.SortStableFunc(projects, func(a, b Project) int { return cmp.Compare(weight[b.ID], weight[a.ID]) })
	var parts []string
	var hidden int
	var hiddenBytes int64
	for _, p := range projects {
		if weight[p.ID] == 0 || len(parts) == named {
			break
		}
		if !s.sees(ctx, viewer, p) {
			hidden, hiddenBytes = hidden+1, hiddenBytes+weight[p.ID]
			continue
		}
		parts = append(parts, p.OrgSlug+"/"+p.Slug+" ("+size(en, weight[p.ID])+")")
	}
	if hidden > 0 {
		parts = append(parts, textos.ProyectoBaseAEspOcultos.T(en, hidden)+" ("+size(en, hiddenBytes)+")")
	}
	return strings.Join(parts, ", ")
}
