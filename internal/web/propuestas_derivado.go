package web

// «Desde un derivado»: quien no es miembro propone desde su copia, eligiendo derivado, tronco y hasta qué @N. jighub no le pide
// nada más: de dónde empieza el rango sale del corte del derivado, del nacimiento del tronco o de la versión anterior.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// PropForkTrunk es un tronco de un derivado, aparte de `principal`.
type PropForkTrunk struct {
	Name string
	Tip  uint64
}

// propForkValue es lo que manda el desplegable: el derivado y, si no es `principal`, su tronco (un nombre de tronco no lleva «:»).
func propForkValue(fork, trunk string) string {
	if trunk == "" {
		return fork
	}
	return fork + ":" + trunk
}

// forkTrunks son los troncos abiertos de un derivado desde los que se puede proponer. Los `propuesta/N` son de las propuestas
// que ese derivado recibió, no trabajo de quien propone. Si jig no contesta queda `principal`.
func (s *Server) forkTrunks(ctx context.Context, jigdProject string) []PropForkTrunk {
	res, err := s.jd.Trunks(jigd.WithTrunk(ctx, ""), jigdProject)
	if err != nil {
		slog.WarnContext(ctx, "propuestas: no se pudieron leer los troncos de un derivado", "proyecto", jigdProject, "error", err)
		return nil
	}
	var out []PropForkTrunk
	for _, t := range res.Trunks {
		if t.Name != trunks.Principal && !t.IsClosed() && trunks.ProposalOf(t.Name) == 0 {
			out = append(out, PropForkTrunk{Name: t.Name, Tip: t.Tip})
		}
	}
	return out
}

// derivedSource arma el origen de lo que se eligió. El derivado tiene que serlo de este proyecto y quien propone, poder entrar
// cambios en él: con otro identificador, o sin ese permiso, se contesta igual que si no existiera.
func (s *Server) derivedSource(ctx context.Context, ref ProjectRef, u *store.User, vm *PropFormVM) (*proposals.SourceInput, error) {
	text, trunk, _ := strings.Cut(vm.Fork, ":")
	id, err := uuid.Parse(text)
	if err != nil {
		return nil, errors.New("Elige el derivado de donde sale el cambio.")
	}
	fp, _, err := s.com.ProjectAcross(ctx, id)
	if err != nil || fp == nil || fp.OriginProjectID == nil || *fp.OriginProjectID != ref.Project.ID || fp.JigdUnlinkedName != nil || !s.canWriteThere(ctx, *fp, u) {
		return nil, errors.New("Ese proyecto no es un derivado tuyo de este.")
	}
	ask := proposals.SourceAsk{Project: *fp, Trunk: trunk, Consent: true} // el formulario enseña el aviso
	number := func(text string) (*uint64, error) {
		if text == "" {
			return nil, nil
		}
		n, err := strconv.ParseUint(strings.TrimPrefix(text, "@"), 10, 64)
		if err != nil {
			return nil, errors.New("Escribe cada cambio como un número, por ejemplo 12.")
		}
		return &n, nil
	}
	if ask.From, err = number(vm.From); err != nil {
		return nil, err
	}
	if ask.To, err = number(vm.To); err != nil {
		return nil, err
	}
	var prev *proposals.Source
	if vm.Update != nil {
		prev = vm.Update.Source
	}
	return s.props.ResolveSource(ctx, ref.Project, *u, ask, prev)
}

// propDerivadoUpdate deja elegidos el derivado y el tronco de la versión anterior, si quien mira puede proponer desde él. Un
// tronco ya cerrado se sigue leyendo, así que se ofrece aunque no salga en la lista de abiertos.
func (s *Server) propDerivadoUpdate(vm *PropFormVM, pr proposals.Proposal) {
	if pr.Source == nil {
		return
	}
	id := pr.Source.ProjectID.String()
	i := slices.IndexFunc(vm.Forks, func(f PropFork) bool { return f.ID == id })
	if i < 0 {
		return
	}
	trunk := pr.Source.Trunk
	if trunk != "" && !slices.ContainsFunc(vm.Forks[i].Trunks, func(t PropForkTrunk) bool { return t.Name == trunk }) {
		vm.Forks[i].Trunks = append(vm.Forks[i].Trunks, PropForkTrunk{Name: trunk, Tip: pr.Source.To})
	}
	vm.Mode, vm.Fork = "derivado", propForkValue(id, trunk)
}
