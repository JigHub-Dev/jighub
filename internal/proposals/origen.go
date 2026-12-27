package proposals

// Proponer desde un derivado: quién puede, qué hay que confirmar y lo que se deduce. Es lo mismo para web, API, MCP y jh.

import (
	"context"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/terminalid"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

var (
	// ErrNoSource: un derivado que no existe, que no se puede leer o que no es tuyo se contesta igual.
	ErrNoSource = diTexto(textos.RevisionUnionOrigenNoEsTuyo)
	// ErrConfirmPrivate: falta confirmar que se enseñan archivos de un derivado que no es público.
	ErrConfirmPrivate = diTexto(textos.RevisionUnionOrigenConfirma)
)

// Exposes dice si proponer en p lo de src puede enseñar a quien lea la propuesta algo que en src no puede ver.
func Exposes(p, src store.Project) bool {
	switch src.Visibility {
	case authz.VisPublic:
		return false
	case authz.VisInternal:
		return p.Visibility == authz.VisPublic || p.OrgID != src.OrgID
	}
	return true
}

func derivedFrom(src, p store.Project) bool {
	return src.OriginProjectID != nil && *src.OriginProjectID == p.ID
}

// maySource dice si u puede proponer en p lo de src. Con token hace falta que alcance a leer src y a proponer en p, y nada más.
// La cuenta, además, tiene que poder entrar cambios en el derivado: poder leerlo no lo hace tuyo, y proponerlo lo publica.
// La de un agente es su permiso efectivo (authz.ProjectRole): su rol en el derivado, recortado al de quien responde por él.
func (s *Service) maySource(ctx context.Context, p store.Project, u store.User, src store.Project) error {
	if !linked(p, src) || src.JigdUnlinkedName != nil {
		return ErrNoSource
	}
	if s.access == nil { // solo las pruebas: web.New conecta los permisos
		return nil
	}
	who := authz.ActorIn(ctx, u)
	there := rls.WithOrg(ctx, src.OrgID) // el derivado puede ser de otra organización
	if !s.access.Can(there, who, authz.ProjectRead, authz.ProjectRes(src)) {
		return ErrNoSource
	}
	if derivedFrom(src, p) && !s.access.Can(there, authz.ActorOf(u), authz.ProjectLand, authz.ProjectRes(src)) {
		return ErrNoSource
	}
	if !s.access.Can(ctx, who, authz.ProjectPropose, authz.ProjectRes(p)) {
		return diTexto(textos.RevisionUnionOrigenNoPuedes)
	}
	return nil
}

// admitSource se pide al abrir y al actualizar, antes de leer nada del origen.
func (s *Service) admitSource(ctx context.Context, p store.Project, u store.User, src SourceInput) error {
	if err := s.maySource(ctx, p, u, src.Project); err != nil {
		return err
	}
	if derivedFrom(src.Project, p) && !src.Consent && Exposes(p, src.Project) {
		return ErrConfirmPrivate
	}
	return nil
}

// SourceAsk es lo que dice quien propone desde un derivado; lo que no diga se deduce.
type SourceAsk struct {
	Project  store.Project
	Trunk    string // "" o `principal`
	From, To *uint64
	Consent  bool // vio el aviso de que se enseña lo de un derivado que no es público
}

// ResolveSource completa el rango. Sin From: en una versión nueva del mismo derivado y tronco, el comienzo de la anterior (prev),
// para no perder nada; si no, el nacimiento del tronco o el corte del derivado. Sin To, la punta.
func (s *Service) ResolveSource(ctx context.Context, p store.Project, u store.User, ask SourceAsk, prev *Source) (*SourceInput, error) {
	if err := s.maySource(ctx, p, u, ask.Project); err != nil {
		return nil, err
	}
	trunk := ask.Trunk
	if trunk == trunks.Principal {
		trunk = ""
	}
	if trunk != "" && trunks.ValidTrunkName(trunk) != nil {
		return nil, diTexto(textos.RevisionUnionTroncoInvalido)
	}
	src := &SourceInput{Project: ask.Project, Trunk: trunk, Consent: ask.Consent}
	switch {
	case ask.From != nil:
		src.From = *ask.From
	case prev != nil && prev.ProjectID == ask.Project.ID && prev.Trunk == trunk:
		src.From = prev.From
	case trunk != "":
		src.From = 1
	case ask.Project.OriginTx != nil:
		src.From = uint64(*ask.Project.OriginTx)
	}
	if ask.To != nil {
		src.To = *ask.To
		return src, nil
	}
	lr, err := s.jig.Log(jigd.WithTrunk(ctx, trunk), ask.Project.JigdProject, 0, 0, 1)
	switch {
	case jigd.IsNotFound(err) && trunk != "":
		return nil, diTexto1(textos.RevisionUnionOrigenSinTronco, trunk)
	case err != nil:
		slog.ErrorContext(ctx, "propuestas: no se pudo leer la punta de un derivado", "proyecto", ask.Project.Slug, "error", err)
		return nil, diTexto(textos.RevisionUnionOrigenNoSeLee)
	}
	src.To = lr.Tip
	if ask.From == nil && src.To <= src.From {
		return nil, diTexto1(textos.RevisionUnionOrigenNada, src.From)
	}
	return src, nil
}

// FindDerived busca «organización/proyecto» en cualquier organización. No autoriza nada: quien llama pasa por ResolveSource.
func (s *Service) FindDerived(ctx context.Context, path string) (store.Project, bool) {
	org, slug, ok := strings.Cut(path, "/")
	if !ok || org == "" || slug == "" {
		return store.Project{}, false
	}
	ctx = rls.Maintenance(ctx, "propuestas: el derivado que se nombra, sea de la organización que sea") // idioma: no (motivo de RLS)
	o, err := s.q.GetOrgBySlug(ctx, org)
	if err != nil {
		return store.Project{}, false
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: o.ID, Slug: slug})
	return p, err == nil
}

// SourceQuery pregunta desde qué derivados se puede proponer: por su proyecto de jig (lo que sabe una carpeta) o por su nombre
// en jighub. Con Proposal, el rango es el de una versión nueva de esa propuesta.
type SourceQuery struct {
	JigProject, Derived, Trunk string
	Proposal                   int
}

// SourceOption es un derivado desde el que quien pregunta puede proponer, con el rango que saldría ahora.
type SourceOption struct {
	Derived, Destination string // organización/proyecto
	JigProject, Trunk    string
	From, Tip            uint64
	Confirm              bool // proponer pide confirmar que se enseña lo de un derivado que no es público
	// Las organizaciones de los dos, para quien tiene que mirar algo más de ellas (el SSO de la API).
	DerivedOrg, DestinationOrg uuid.UUID
}

// Sources son los derivados con los que u puede proponer ahora. Si el único que había no vale por su rango o su tronco, dice por qué.
func (s *Service) Sources(ctx context.Context, u store.User, in SourceQuery) ([]SourceOption, error) {
	all := rls.Maintenance(ctx, "propuestas: los derivados desde los que puede proponer una cuenta") // idioma: no (motivo de RLS)
	var found []store.Project
	switch {
	case in.Derived != "":
		if p, ok := s.FindDerived(ctx, in.Derived); ok {
			found = []store.Project{p}
		}
	case in.JigProject != "":
		rows, err := s.q.ListProjectsByJigdName(all, in.JigProject)
		if err != nil {
			return nil, err
		}
		found = rows
	default:
		return nil, diTexto(textos.RevisionUnionOrigenDi)
	}
	out := []SourceOption{}
	var why error
	for _, fp := range found {
		if fp.OriginProjectID == nil || fp.JigdDoubtMs != nil {
			continue
		}
		orig, err := s.q.GetProjectByID(all, *fp.OriginProjectID)
		if err != nil || orig.JigdDoubtMs != nil || orig.ArchivedAt.Valid {
			continue
		}
		there := rls.WithOrg(ctx, orig.OrgID)
		if s.maySource(there, orig, u, fp) != nil {
			continue // sin permiso no se dice ni que existe
		}
		var prev *Source
		if in.Proposal > 0 {
			if cur, err := s.Get(there, orig, in.Proposal); err == nil {
				prev = cur.Source
			}
		}
		src, err := s.ResolveSource(there, orig, u, SourceAsk{Project: fp, Trunk: in.Trunk}, prev)
		if err != nil {
			why = err
			continue
		}
		derived, err := s.q.GetOrg(all, fp.OrgID)
		if err != nil {
			return nil, err
		}
		dest, err := s.q.GetOrg(all, orig.OrgID)
		if err != nil {
			return nil, err
		}
		out = append(out, SourceOption{
			Derived: derived.Slug + "/" + fp.Slug, Destination: dest.Slug + "/" + orig.Slug, JigProject: fp.JigdProject, Trunk: src.Trunk,
			From: src.From, Tip: src.To, Confirm: Exposes(orig, fp), DerivedOrg: fp.OrgID, DestinationOrg: orig.OrgID,
		})
	}
	if len(out) == 0 && why != nil {
		return nil, why
	}
	return out, nil
}

// Origin es el proyecto del que salió una propuesta, para quien puede leerlo.
type Origin struct {
	Project  string // organización/proyecto
	Trunk    string // "" es `principal`
	From, To uint64
	// NextVersion es la orden de jh con la que quien la propuso sube otra versión desde él; vacía si no es suya, si ya no
	// admite versiones o si ya no puede proponer desde él.
	NextVersion string
}

// OriginOf es de dónde salió pr, una propuesta de p. Es nil si no salió de otro proyecto o si may no deja leerlo: desde fuera
// no se distingue cuál. Sin u (nadie con sesión) no hay orden.
func (s *Service) OriginOf(ctx context.Context, p store.Project, pr Proposal, u *store.User, may MayProject) *Origin {
	if pr.Source == nil {
		return nil
	}
	d, err := s.q.GetProjectByID(rls.Maintenance(ctx, "propuestas: el proyecto del que salió una, para decirlo a quien puede leerlo"), pr.Source.ProjectID) // idioma: no (motivo de RLS)
	if err != nil {
		slog.WarnContext(ctx, "propuestas: no se pudo leer de dónde salió una", "proyecto", p.Slug, "propuesta", pr.Number, "error", err)
		return nil
	}
	there := rls.WithOrg(ctx, d.OrgID)
	if !may(there, authz.ProjectRead, d) {
		return nil
	}
	org, err := s.q.GetOrg(there, d.OrgID)
	if err != nil {
		slog.WarnContext(ctx, "propuestas: no se pudo leer de dónde salió una", "proyecto", p.Slug, "propuesta", pr.Number, "error", err)
		return nil
	}
	o := &Origin{Project: org.Slug + "/" + d.Slug, Trunk: pr.Source.Trunk, From: pr.Source.From, To: pr.Source.To}
	// A una parte de una repartida, otra versión desde el derivado le traería también lo de las otras partes.
	if u == nil || revisable(pr) != nil || pr.SplitPart || !derivedFrom(d, p) || d.ArchivedAt.Valid || p.ArchivedAt.Valid ||
		d.JigdDoubtMs != nil || p.JigdDoubtMs != nil || !s.ActsForAuthor(ctx, u.ID, pr) || s.TakesNew(ctx, p) != nil ||
		s.maySource(ctx, p, *u, d) != nil {
		return o
	}
	o.NextVersion = terminalid.NextVersion(o.Project, o.Trunk, pr.Number, pr.Rev, Exposes(p, d))
	return o
}
