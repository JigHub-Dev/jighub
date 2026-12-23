package web

import (
	"context"

	"jighub/internal/api"
	"jighub/internal/store"
)

// accountSteps son los pasos de `/bienvenida` para la API: los mismos grupos, en una lista.
func (s *Server) accountSteps(ctx context.Context, u store.User) ([]api.AccountStep, error) {
	facts, err := s.com.WelcomeFacts(ctx, u)
	if err != nil {
		return nil, err
	}
	var out []api.AccountStep
	for _, g := range s.welcomeSteps(ctx, u, facts) {
		for _, st := range g.Steps {
			href := st.Href
			if st.Done {
				href = "/bienvenida"
			}
			out = append(out, api.AccountStep{Group: g.Title, Title: st.Title, Detail: st.Body, Href: href, Done: st.Done})
		}
	}
	return out, nil
}
