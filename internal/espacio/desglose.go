package espacio

// Qué ocupa un proyecto, clase por clase, para quien lo administra. Es todo lo que jighub puede atribuir a un proyecto: lo que no
// es de ninguno (fragmentos, fotos, logos, copias de proyectos borrados, lo apartado por importaciones y exportaciones) va solo en
// Ajustes → Espacio. Quién paga cada cosa lo dice la nota cuando no es el dueño del proyecto.

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Las claves de cada clase (las que dan la API, MCP y `jh`).
const (
	PartCode        = "code"
	PartUploads     = "uploads"
	PartReleases    = "releases"
	PartPackages    = "packages"
	PartRunFiles    = "run_files"
	PartRunLogs     = "run_logs"
	PartProposals   = "proposals"
	PartIssueImages = "issue_images"
	PartCovers      = "covers_wiki"
	PartChecks      = "checks"
	PartTexts       = "texts"
)

// Part es una clase de lo que ocupa un proyecto.
type Part struct {
	Key, Name, Note string
	Bytes           int64
}

// Breakdown es lo que ocupa un proyecto.
type Breakdown struct {
	// Parts van de mayor a menor, sin las vacías.
	Parts []Part
	Total int64
	// Stale: jig no contestó y el código es el de la última medida. Unmeasured: el código no se puede medir (jig sin esa operación
	// o proyecto desligado) y no va en el total.
	Stale, Unmeasured bool
}

// Breakdown dice qué ocupa p. No mira permisos: quien llama ya comprobó que se administra el proyecto.
func (s *Service) Breakdown(ctx context.Context, p store.Project) (Breakdown, error) {
	ctx = cross(ctx)
	n, err := store.New(s.pool).SumProjectStorage(ctx, p.ID)
	if err != nil {
		return Breakdown{}, err
	}
	var out Breakdown
	var code, uploads int64
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		out.Unmeasured = true
	} else {
		asking, cancel := context.WithTimeout(ctx, cmp.Or(s.PlanWait, planWait))
		u, err := s.jig.Usage(jigd.WithIdentity(asking, jigd.Identity{}), p.JigdProject)
		cancel()
		switch {
		case err == nil:
			code, uploads = u.Billable(), u.UploadBytes
		case jigd.IsNotFound(err): // ya no está en jig: no ocupa
		case isOutdated(err):
			out.Unmeasured = true
		default:
			slog.WarnContext(ctx, "espacio: el desglose enseña la última medida del código", "proyecto", p.Slug, "error", err)
			code, out.Stale = n.Measured, true
		}
	}
	for _, part := range []Part{
		{Key: PartCode, Name: "Código e historial", Note: "El historial conserva lo borrado: quitar archivos no lo encoge.", Bytes: code},
		{Key: PartUploads, Name: "Subidas que todavía no entraron", Note: "Un cambio rechazado puede ocuparlo hasta la siguiente limpieza.", Bytes: uploads},
		{Key: PartReleases, Name: "Versiones", Note: "Adjuntos, descargables y notas.", Bytes: n.Releases},
		{Key: PartPackages, Name: "Paquetes", Note: "Archivos, README y metadatos.", Bytes: n.Packages},
		{Key: PartRunFiles, Name: "Archivos de ejecuciones", Note: "Lo que dejaron las tareas en runners.", Bytes: n.RunFiles},
		{Key: PartRunLogs, Name: "Registros de ejecuciones", Note: "Registro y salida final de cada una.", Bytes: n.RunLogs},
		{Key: PartProposals, Name: "Contenido de propuestas", Note: "Lo de fuera lo paga quien lo propuso, y parte de lo unido puede no contar.", Bytes: n.Proposals},
		{Key: PartIssueImages, Name: "Imágenes y archivos en issues", Note: "Las paga quien las sube.", Bytes: n.IssueImages},
		{Key: PartCovers, Name: "Portada y wiki", Note: "La imagen de portada y las de la wiki.", Bytes: n.Covers},
		{Key: PartChecks, Name: "Comprobaciones de CI y análisis", Note: "Los estados reportados, su historial y los informes de análisis guardados.", Bytes: n.Checks},
		{Key: PartTexts, Name: "Conversación", Note: "Comentarios, issues y notas de incidente.", Bytes: n.Texts},
	} {
		if part.Bytes > 0 {
			out.Parts = append(out.Parts, part)
			out.Total += part.Bytes
		}
	}
	slices.SortStableFunc(out.Parts, func(a, b Part) int { return cmp.Compare(b.Bytes, a.Bytes) })
	return out, nil
}

// isOutdated dice si el jigd instalado no sabe medir.
func isOutdated(err error) bool {
	var je *jigd.Error
	return errors.As(err, &je) && je.Code == jigd.CodeOutdated
}
