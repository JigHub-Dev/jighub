package espacio

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// named es cuántos proyectos se nombran en el aviso.
const named = 3

// installationSays es el rechazo cuando quien no tiene sitio es el servidor: no culpa a nadie ni le pide liberar lo suyo.
const installationSays = "No queda sitio en el servidor para esto. No es por tu cuenta y lo tuyo no se toca: se puede leer, " +
	"descargar y borrar. Vuelve a probar más tarde o avisa a quien administra la instalación."

// UploadsRule es lo que hay que saber de una subida que no entró. jig no dice cuándo la suelta: no se promete un plazo.
const UploadsRule = "Lo que se sube cuenta en el espacio del proyecto mientras está en el servidor. Un cambio rechazado puede ocuparlo hasta la siguiente limpieza."

// UploadsNote dice cuánto de lo ocupado son subidas que no entraron. Vacío si no hay o no se sabe.
func UploadsNote(bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	return "De lo que ocupa, " + quota.Size(bytes) + " son subidas que todavía no entraron."
}

// Explain es el aviso de «no queda sitio» para quien lo recibe: cuánto ocupa el dueño del espacio que gasta org, qué proyectos
// pesan más (solo los que viewer puede ver) y cómo salir. need es lo que se quería meter (0: no se sabe). Vacío si ahí no hay
// tope o no se puede leer: quien llama deja entonces su mensaje.
func (s *Service) Explain(ctx context.Context, org, viewer uuid.UUID, need int64) string {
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
		return installationSays
	}
	if ov.Limit == nil || ov.global != nil && need > 0 && ov.Used()+need <= *ov.Limit { // al dueño le cabe: no se le culpa
		return ""
	}
	msg := "No queda espacio: el dueño de este proyecto ocupa " + quota.Size(ov.Used()) + " de " + quota.Size(*ov.Limit)
	if need > 0 {
		msg += " y esto necesita unos " + quota.Size(need)
	}
	msg += "."
	if note := UploadsNote(s.visibleUploads(ctx, ov, viewer)); note != "" {
		msg += " " + note
	}
	if heavy := s.heaviest(ctx, ov, viewer); heavy != "" {
		msg += " Lo que más pesa: " + heavy + "."
	}
	return msg + " Para hacer sitio, borra adjuntos de versiones, retira versiones de paquetes, borra ejecuciones de tareas antiguas en los ajustes del proyecto o borra la copia de tus propuestas cerradas o unidas en Ajustes → Espacio. Si borras un proyecto, la copia que se guarda de él sigue " +
		"contando hasta que caduca. Quitar archivos del código no libera nada: el historial los conserva. " + UploadsRule + " La administración de la instalación puede subir el tope."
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
func (s *Service) heaviest(ctx context.Context, ov Overview, viewer uuid.UUID) string {
	size := map[uuid.UUID]int64{}
	for _, p := range ov.Projects {
		size[p.ID] += p.Bytes
	}
	for _, r := range ov.Releases {
		size[r.ProjectID] += r.Bytes
	}
	for _, k := range ov.Packages {
		size[k.ProjectID] += k.Bytes
	}
	for _, r := range ov.Runs {
		size[r.ProjectID] += r.Bytes
	}
	projects := slices.Clone(ov.Projects)
	slices.SortStableFunc(projects, func(a, b Project) int { return cmp.Compare(size[b.ID], size[a.ID]) })
	var parts []string
	var hidden int
	var hiddenBytes int64
	for _, p := range projects {
		if size[p.ID] == 0 || len(parts) == named {
			break
		}
		if !s.sees(ctx, viewer, p) {
			hidden, hiddenBytes = hidden+1, hiddenBytes+size[p.ID]
			continue
		}
		parts = append(parts, p.OrgSlug+"/"+p.Slug+" ("+quota.Size(size[p.ID])+")")
	}
	if hidden > 0 {
		word := "proyectos que no puedes ver"
		if hidden == 1 {
			word = "proyecto que no puedes ver"
		}
		parts = append(parts, strings.Join([]string{strconv.Itoa(hidden), word, "(" + quota.Size(hiddenBytes) + ")"}, " "))
	}
	return strings.Join(parts, ", ")
}
