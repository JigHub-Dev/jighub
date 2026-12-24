package proposals

// Las propuestas de la cola de primera contribución (conv/retencion.go). La de quien nunca ha participado se comprueba
// como cualquiera (cupos, bloqueos, claves, diff) y no se crea: no toma número, no avisa y no se prueba nada hasta que
// una persona que mantiene la aprueba.

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// holdProposal deja en la cola, si toca, la propuesta que pide in, ya comprobada: devuelve entonces un *conv.HeldError (o
// por qué no cabe). base y changes son lo que salió de prepararla.
func (s *Service) holdProposal(ctx context.Context, p store.Project, u store.User, in Input, title string, base uint64, changes []Change) error {
	if s.conv == nil {
		return nil
	}
	cp, actor := s.cp(ctx, p), convActor(u)
	if held, err := s.conv.Holds(ctx, cp, actor); err != nil || !held {
		return err
	}
	hp := &conv.HeldProposal{BaseTx: base, On: in.On, Draft: in.Draft, Patch: in.Patch, AllowSecrets: in.AllowSecrets}
	size := len(in.Patch)
	for _, f := range in.Files {
		size += len(f.Path) + len(f.Content)
		hp.Files = append(hp.Files, conv.HeldFile{Path: f.Path, Content: f.Content, Delete: f.Delete, Executable: f.Executable, SetMode: f.SetMode})
	}
	for _, c := range changes {
		size += len(c.Path) + len(c.OldPath) + len(c.Diff)
		hp.Changes = append(hp.Changes, conv.HeldChange{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Diff: c.Diff, Binary: c.Binary})
	}
	if size > conv.MaxHeldProposal {
		return conv.ErrHeldBig
	}
	if in.Source != nil {
		hp.Source = &conv.HeldSource{Project: in.Source.Project.ID, Org: in.Source.Project.OrgID, Trunk: in.Source.Trunk,
			From: in.Source.From, To: in.Source.To, Consent: in.Source.Consent}
	}
	return s.conv.Hold(ctx, cp, actor, conv.Held{Kind: conv.HeldKindProposal, Title: title,
		Body: strings.ReplaceAll(in.Body, "\r\n", "\n"), Extra: conv.HeldExtra{Proposal: hp}})
}

// ApproveHeld abre la propuesta que esperaba en la cola, firmada por quien la mandó y sobre la misma base: ahora toma
// número, avisa y dispara lo que dispare. Sus pruebas siguen pidiendo aprobación como las de cualquiera sin rol. by ya se
// comprobó que es una persona que mantiene el proyecto.
func (s *Service) ApproveHeld(ctx context.Context, p store.Project, h conv.Held, by uuid.UUID) (Proposal, error) {
	hp := h.Extra.Proposal
	if h.Kind != conv.HeldKindProposal || hp == nil || h.ProjectID != p.ID || h.State == conv.HeldApproved {
		return Proposal{}, conv.ErrHeldDecided
	}
	u, err := s.q.GetUser(ctx, h.AuthorID)
	if err != nil {
		return Proposal{}, err
	}
	in := Input{Title: h.Title, Body: h.Body, BaseTx: hp.BaseTx, On: hp.On, Draft: hp.Draft, Patch: hp.Patch, AllowSecrets: hp.AllowSecrets, released: true}
	for _, f := range hp.Files {
		in.Files = append(in.Files, FileInput{Path: f.Path, Content: f.Content, Delete: f.Delete, Executable: f.Executable, SetMode: f.SetMode})
	}
	if x := hp.Source; x != nil {
		src, err := s.q.GetProjectByID(rls.WithOrg(ctx, x.Org), x.Project)
		if err != nil {
			return Proposal{}, fail("El derivado del que salía esta propuesta ya no está: solo puedes rechazarla.")
		}
		in.Source = &SourceInput{Project: src, Trunk: x.Trunk, From: x.From, To: x.To, Consent: x.Consent}
	}
	return s.Create(conv.Releasing(ctx, p.ID, h.ID, by), p, u, in)
}
