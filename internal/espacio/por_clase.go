package espacio

// Lo que ocupa un dueño por clase (quota.Use), para decirlo cuando no queda sitio. Quien no puede leer un proyecto no ve sus
// cifras por clase.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// uses es lo que ocupa el dueño, por clase. La copia para `git clone` solo se sabe aparte si se acaba de preguntar a jig.
func (st State) uses() []quota.Use {
	var code, mirror, uploads int64
	for _, p := range st.Projects {
		code += p.Bytes - p.Mirror
		mirror += p.Mirror
		uploads += p.Uploads()
	}
	repo := quota.Code
	if !st.live {
		repo = quota.Repos
	}
	o := st.Other
	return []quota.Use{
		{Class: repo, Bytes: code},
		{Class: quota.GitCopy, Bytes: mirror},
		{Class: quota.Uploads, Bytes: uploads},
		{Class: quota.Files, Bytes: st.Attachments},
		{Class: quota.Proposals, Bytes: o.Proposals},
		{Class: quota.Runs, Bytes: o.TaskFiles},
		{Class: quota.Copies, Bytes: st.Backups},
		{Class: quota.Rest, Bytes: o.Covers + o.Logos + o.Photos + o.Checks + o.Texts + o.Images + st.Held},
	}
}

// usesSeen es uses hasta donde viewer puede verlo: si no ve algún proyecto, solo se cuenta por clase lo de los que ve; lo que no es
// de un proyecto (propuestas, copias de borrados, conversación…) puede salir de los otros y tampoco se desglosa.
func (s *Service) usesSeen(ctx context.Context, st State, viewer uuid.UUID) []quota.Use {
	view := State{live: st.live}
	seen := map[uuid.UUID]bool{}
	for _, p := range st.Projects {
		if s.sees(ctx, viewer, p) {
			seen[p.ID] = true
			view.Projects = append(view.Projects, p)
		}
	}
	if len(view.Projects) == len(st.Projects) {
		return st.uses()
	}
	all := cross(ctx)
	q := store.New(s.pool)
	releases, err := q.ListReleaseStorage(all, st.Orgs)
	if err != nil {
		return view.uses()
	}
	for _, r := range releases {
		if seen[r.ProjectID] {
			view.Attachments += r.Bytes
		}
	}
	packages, err := q.ListPackageStorage(all, st.Orgs)
	if err != nil {
		return view.uses()
	}
	for _, r := range packages {
		if seen[r.ProjectID] {
			view.Attachments += r.Bytes
		}
	}
	runs, err := q.ListRunStorage(all, st.Orgs)
	if err != nil {
		return view.uses()
	}
	for _, r := range runs {
		if seen[r.ProjectID] {
			view.Other.TaskFiles += r.Bytes
		}
	}
	return view.uses()
}

// forViewer deja en el rechazo solo las cifras por clase que puede ver quien hace la petición. Sin nadie en ctx (trabajo de
// fondo) quedan todas.
func (s *Service) forViewer(ctx context.Context, full *quota.Exceeded, st State) {
	if who, ok := authz.ActorFrom(ctx); ok && !full.Installation {
		full.Uses = s.usesSeen(ctx, st, who.ID)
	}
}
