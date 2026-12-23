package authz

import "context"

// MaintainsAll dice si actor puede ajustar todos esos proyectos de jig (las claves). Es lo que pide marcar un tropiezo como
// resuelto, que vale para todos los proyectos donde se da. Uno que jighub no conoce, o en duda, cuenta como que no.
func (a *Authorizer) MaintainsAll(ctx context.Context, actor Actor, jigdProjects map[string]int) bool {
	all, err := a.q.ListAllProjects(ctx)
	if err != nil {
		return false
	}
	mine := map[string]bool{}
	for _, p := range all {
		if _, hit := jigdProjects[p.JigdProject]; hit && p.JigdDoubtMs == nil && a.Can(ctx, actor, ProjectSettings, ProjectRes(p)) {
			mine[p.JigdProject] = true
		}
	}
	return len(mine) == len(jigdProjects)
}
