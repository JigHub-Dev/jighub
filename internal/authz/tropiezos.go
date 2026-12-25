package authz

import "context"

// MaintainsAll dice si actor puede ajustar todos esos proyectos de jig (las claves). Es lo que pide marcar un tropiezo como
// resuelto, que vale para todos los proyectos donde se da. Uno que jighub no conoce, o en duda, cuenta como que no.
func (a *Authorizer) MaintainsAll(ctx context.Context, actor Actor, jigdProjects map[string]int) bool {
	return a.Maintains(actor)(ctx, jigdProjects)
}

// Maintains es MaintainsAll para quien pregunta por muchos tropiezos en una petición: cada proyecto se lee y se decide una vez.
// Lo que devuelve no se comparte entre peticiones ni entre gorrutinas.
func (a *Authorizer) Maintains(actor Actor) func(context.Context, map[string]int) bool {
	seen := map[string]bool{}
	return func(ctx context.Context, jigdProjects map[string]int) bool {
		var missing []string
		for name := range jigdProjects {
			if _, ok := seen[name]; !ok {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			rows, err := a.q.ListProjectsByJigdNames(ctx, missing)
			if err != nil {
				return false
			}
			for _, name := range missing {
				seen[name] = false
			}
			for _, p := range rows {
				if p.JigdDoubtMs == nil && !seen[p.JigdProject] && a.Can(ctx, actor, ProjectSettings, ProjectRes(p)) {
					seen[p.JigdProject] = true
				}
			}
		}
		for name := range jigdProjects {
			if !seen[name] {
				return false
			}
		}
		return true
	}
}
