package web

// Plantillas de discusión por categoría (community.DiscussionTemplates): cuál precarga el texto, el cambio de categoría sin
// pisar lo escrito y el formulario que vuelve entero tras un envío que no pasó.

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/auth"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

type discTemplates struct {
	list     []community.DiscussionTemplate
	warnings []issues.Warning
}

// discussionTemplates son las que valen en ref para quien mira: las suyas o, si no trae ninguna, las del proyecto `perfil` de
// su organización, siempre que lo pueda ver. Los avisos de estas son de quien mantiene `perfil`.
func (s *Server) discussionTemplates(ctx context.Context, ref vbase.ProjectRef, u *store.User) discTemplates {
	own := s.ownDiscussionTemplates(ctx, ref)
	if len(own.list) > 0 || len(own.warnings) > 0 {
		return own
	}
	if info, err := s.rootInfoOf(ctx, ref.Project); err != nil || community.HasDiscussionTemplates(info.Root) {
		return own
	}
	profile, ok := s.profileSource(ctx, ref, u)
	if !ok {
		return own
	}
	list := s.ownDiscussionTemplates(ctx, profile).list
	return discTemplates{list: community.InheritedDiscussionTemplates(list, profile.Org.Slug+"/"+profile.Project.Slug)}
}

// ownDiscussionTemplates lee las plantillas de la punta del tronco. Si no se puede saber cuáles hay, no hay ninguna: nunca
// impide abrir la discusión.
func (s *Server) ownDiscussionTemplates(ctx context.Context, ref vbase.ProjectRef) discTemplates {
	p := ref.Project
	ix, _ := s.q.GetIndexState(ctx, p.ID)
	key := "disctpl:" + s.llave(ctx, p) + ":" + strconv.FormatInt(ix.TouchTip, 10) + ":" + string(idioma.Actual(ctx)) // los avisos van en el idioma de quien mira
	out, _ := memo(s.cache, key, time.Minute, func() (discTemplates, error) {
		root, err := s.com.RootFiles(ctx, p.ID)
		if err != nil {
			return discTemplates{}, err
		}
		list, warnings := community.DiscussionTemplatesIn(ctx, root, func(path string) (string, bool) {
			b, _, err := s.jd.ReadFile(ctx, p.JigdProject, 0, path, issues.MaxTemplateFile)
			if err != nil || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
				return "", false
			}
			return string(b), true
		})
		return discTemplates{list: list, warnings: warnings}, nil
	})
	return out
}

// discussionFormFail responde a un envío que no abrió nada. Lo que la persona puede arreglar vuelve a pintar el formulario con
// todo lo escrito: sin JavaScript, una redirección lo perdería. Un fallo nuestro sigue por finish.
func (s *Server) discussionFormFail(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, err error) {
	if !isUserFacing(err) && tope.RetryIn(err) <= 0 {
		s.finish(w, r, ref.Base()+"/discusiones/nueva", err, "")
		return
	}
	vm := s.discussionFormVM(w, r, ref, &u, formVal(r, "categoria"))
	vm.Typed(r)
	vm.Alert = vbase.Capitalize(auth.Mensaje(r.Context(), err))
	vm.PreloadTemplate()
	s.render(w, r, limitStatus(w, r, err, http.StatusUnprocessableEntity), vtrabajo.DiscussionFormView(vm))
}
