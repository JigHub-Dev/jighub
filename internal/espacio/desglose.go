package espacio

// Qué ocupa un proyecto, clase por clase, para quien lo administra. Es todo lo que jighub puede atribuir a un proyecto: lo que no
// es de ninguno (fotos, logos, copias de proyectos borrados, lo apartado por importaciones y exportaciones) va solo en
// Ajustes → Espacio. Quién paga cada cosa lo dice la nota cuando no es el dueño del proyecto.

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Las claves de cada clase (las que dan la API, MCP y `jh`).
const (
	PartCode        = "code"
	PartGitCopy     = "git_copy"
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

// partTexts son el nombre y la nota de cada clase.
var partTexts = map[string][2]idioma.Texto{
	PartCode:        {textos.ProyectoBaseAEspCodigo, textos.ProyectoBaseAEspCodigoNota},
	PartGitCopy:     {textos.ProyectoBaseAEspCopiaGit, textos.ProyectoBaseAEspCopiaGitNota},
	PartUploads:     {textos.ProyectoBaseAEspSubidas, textos.ProyectoBaseAEspSubidasEstaNota},
	PartReleases:    {textos.ProyectoBaseAEspVersiones, textos.ProyectoBaseAEspVersionesNota},
	PartPackages:    {textos.ProyectoBaseAEspPaquetes, textos.ProyectoBaseAEspPaquetesNota},
	PartRunFiles:    {textos.ProyectoBaseAEspArchivosEjec, textos.ProyectoBaseAEspArchivosEjecN},
	PartRunLogs:     {textos.ProyectoBaseAEspRegistros, textos.ProyectoBaseAEspRegistrosNota},
	PartProposals:   {textos.ProyectoBaseAEspPropuestas, textos.ProyectoBaseAEspPropuestasNota},
	PartIssueImages: {textos.ProyectoBaseAEspImagenes, textos.ProyectoBaseAEspImagenesNota},
	PartCovers:      {textos.ProyectoBaseAEspPortada, textos.ProyectoBaseAEspPortadaNota},
	PartChecks:      {textos.ProyectoBaseAEspChecks, textos.ProyectoBaseAEspChecksNota},
	PartTexts:       {textos.ProyectoBaseAEspConversacion, textos.ProyectoBaseAEspConversacionN},
}

// NameIn es el nombre de la clase en el idioma de ctx; Name lo lleva en español.
func (p Part) NameIn(ctx context.Context) string { return partTexts[p.Key][0].T(ctx) }

// NoteIn es la nota de la clase en el idioma de ctx; Note la lleva en español.
func (p Part) NoteIn(ctx context.Context) string { return partTexts[p.Key][1].T(ctx) }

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
	var code, mirror, uploads int64
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		out.Unmeasured = true
	} else {
		asking, cancel := context.WithTimeout(ctx, cmp.Or(s.PlanWait, planWait))
		u, err := s.jig.Usage(jigd.WithIdentity(asking, jigd.Identity{}), p.JigdProject)
		cancel()
		switch {
		case err == nil:
			code, mirror, uploads = u.Billable()-u.MirrorBytes, u.MirrorBytes, u.UploadBytes
		case jigd.IsNotFound(err): // ya no está en jig: no ocupa
		case isOutdated(err):
			out.Unmeasured = true
		default:
			slog.WarnContext(ctx, "espacio: el desglose enseña la última medida del código", "proyecto", p.Slug, "error", err)
			code, out.Stale = n.Measured, true
		}
	}
	for _, part := range []Part{
		{Key: PartCode, Bytes: code},
		{Key: PartGitCopy, Bytes: mirror},
		{Key: PartUploads, Bytes: uploads},
		{Key: PartReleases, Bytes: n.Releases},
		{Key: PartPackages, Bytes: n.Packages},
		{Key: PartRunFiles, Bytes: n.RunFiles},
		{Key: PartRunLogs, Bytes: n.RunLogs},
		{Key: PartProposals, Bytes: n.Proposals},
		{Key: PartIssueImages, Bytes: n.IssueImages},
		{Key: PartCovers, Bytes: n.Covers},
		{Key: PartChecks, Bytes: n.Checks},
		{Key: PartTexts, Bytes: n.Texts},
	} {
		if part.Bytes > 0 {
			part.Name, part.Note = part.NameIn(enEspanol), part.NoteIn(enEspanol)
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
