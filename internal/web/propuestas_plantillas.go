package web

// Plantillas de propuesta en el formulario (community.ProposalTemplates): cuál precarga la descripción y el cambio de una a
// otra sin pisar lo que escribió quien propone.

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// proposalTemplates son las plantillas que valen en ref para quien mira: las suyas o, si no trae ninguna, las del proyecto
// `perfil` de su organización, siempre que lo pueda ver.
func (s *Server) proposalTemplates(ctx context.Context, ref vbase.ProjectRef, u *store.User, tip uint64) []community.ProposalTemplate {
	own := s.projectTemplates(ctx, ref, tip)
	if len(own) > 0 {
		return own
	}
	if info, err := s.rootInfoOf(ctx, ref.Project); err != nil || community.HasProposalTemplates(info.Root) {
		return own
	}
	profile, ok := s.profileSource(ctx, ref, u)
	if !ok {
		return own
	}
	return community.InheritedTemplates(s.projectTemplates(ctx, profile, 0), profile.Org.Slug+"/"+profile.Project.Slug)
}

// projectTemplates lee las plantillas de la punta del tronco de ref (tip 0: la que haya). Lo que no se puede leer no sale.
func (s *Server) projectTemplates(ctx context.Context, ref vbase.ProjectRef, tip uint64) []community.ProposalTemplate {
	p := ref.Project
	ix, _ := s.q.GetIndexState(ctx, p.ID)
	key := "proptpl:" + s.llave(ctx, p) + ":" + strconv.FormatUint(tip, 10) + ":" + strconv.FormatInt(ix.TouchTip, 10)
	list, _ := memo(s.cache, key, time.Minute, func() ([]community.ProposalTemplate, error) {
		root, err := s.com.RootFiles(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		return community.ProposalTemplates(root, func(path string) (string, bool) {
			b, _, err := s.jd.ReadFile(ctx, p.JigdProject, tip, path, community.MaxProposalTemplateBytes)
			if err != nil || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
				return "", false
			}
			return strings.ReplaceAll(string(b), "\r\n", "\n"), true
		}), nil
	})
	return list
}
