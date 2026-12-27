package esperapormi

// De qué pedido es cada cosa. Aquí solo se mira a qué issue o a qué @N apunta; a qué pedido pertenece eso lo dice
// issues.RequestsOf. Lo que no apunta a ninguno de los dos queda sin pedido: no se inventa.

import (
	"context"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/porrevisar"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

type ref struct {
	project uuid.UUID
	number  int
}

// pedidos contesta, por posición en page, el pedido de cada una; son las mismas consultas sean las que sean. orgs guarda el
// nombre de cada organización ya leída.
func (s Service) pedidos(ctx context.Context, byID map[uuid.UUID]store.Project, orgs map[uuid.UUID]string, page []entry) ([]*Pedido, error) {
	about := make([]issues.About, len(page))
	proposals := map[ref][]int{} // propuesta → filas
	for i, e := range page {
		it := e.it
		if _, ok := byID[it.Project]; !ok {
			continue
		}
		about[i].Project = it.Project
		switch {
		case it.More().Issue > 0:
			about[i].Issue = it.More().Issue
		case it.Kind == porrevisar.KindTries, it.Kind == porrevisar.KindCapped, it.Kind == porrevisar.KindNoAgent:
			about[i].Issue = it.Number
		case isProposal(it):
			k := ref{it.Project, it.Number}
			proposals[k] = append(proposals[k], i)
		case it.Kind == porrevisar.KindChange:
			about[i].Change = it.Tx
		default:
			if tx, ok := heldTx(it); ok {
				about[i].Change = tx
			}
		}
	}
	if err := s.ofProposals(ctx, byID, proposals, page, about); err != nil {
		return nil, err
	}

	readable := map[uuid.UUID]issues.Readable{}
	for id, p := range byID {
		readable[id] = issues.Readable{Project: conv.Project{ID: id, OrgID: p.OrgID, Slug: p.Slug}, IssuesOff: secciones.Off(p, secciones.Issues)}
	}
	// El nombre de la organización solo cuenta para leer una tarea de jig que escriba `org/proyecto#N`.
	for _, a := range about {
		if a.Change == 0 {
			continue
		}
		slug, err := s.orgSlug(ctx, orgs, byID[a.Project].OrgID)
		if err != nil {
			return nil, err
		}
		r := readable[a.Project]
		r.OrgSlug = slug
		readable[a.Project] = r
	}
	found, err := issues.RequestsOf(ctx, s.Q, readable, about)
	if err != nil {
		return nil, err
	}

	out := make([]*Pedido, len(page))
	for i, r := range found {
		if r == nil {
			continue
		}
		p := byID[r.ProjectID]
		slug, err := s.orgSlug(ctx, orgs, p.OrgID)
		if err != nil {
			return nil, err
		}
		out[i] = &Pedido{Org: slug, Project: p.Slug, Number: r.Issue, Change: r.Change, Title: short(r.Title)}
	}
	return out, nil
}

// ofProposals apunta el issue que la propuesta tiene enlazado y, si no, el que su título o descripción dicen que cierra.
func (s Service) ofProposals(ctx context.Context, byID map[uuid.UUID]store.Project, proposals map[ref][]int, page []entry, about []issues.About) error {
	if len(proposals) == 0 {
		return nil
	}
	var projects []uuid.UUID
	var numbers []string
	for k := range proposals {
		projects, numbers = append(projects, k.project), append(numbers, strconv.Itoa(k.number))
	}
	at := func(project uuid.UUID, key string) []int {
		n, _ := strconv.Atoi(key)
		return proposals[ref{project, n}]
	}
	links, err := s.Q.IssuesLinkedFromProposals(ctx, store.IssuesLinkedFromProposalsParams{ProjectIds: projects, Numbers: numbers})
	if err != nil {
		return err
	}
	for _, l := range links {
		for _, i := range at(l.ProjectID, l.SubjectKey) {
			if about[i].Issue == 0 {
				about[i].Issue, _ = strconv.Atoi(l.TargetKey)
			}
		}
	}
	bodies, err := s.Q.ProposalDescriptions(ctx, store.ProposalDescriptionsParams{ProjectIds: projects, Numbers: numbers})
	if err != nil {
		return err
	}
	text := map[ref]string{}
	for _, b := range bodies {
		n, _ := strconv.Atoi(b.SubjectKey)
		text[ref{b.ProjectID, n}] = b.Body
	}
	for k, rowsOf := range proposals {
		for _, i := range rowsOf {
			if about[i].Issue != 0 {
				continue
			}
			for _, m := range issues.Mentions(page[i].it.Title+"\n"+text[k], byID[k.project].Slug, "") {
				if m.Fixes && m.Project == "" {
					about[i].Issue = m.Number
					break
				}
			}
		}
	}
	return nil
}
