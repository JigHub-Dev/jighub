package releases

// Retirar una versión publicada: tiene un fallo grave o no se debió publicar. No se borra (su marcador y sus archivos siguen,
// y quien la pida por su nombre la baja), pero lo dice en todas partes, no cuenta como «la última» y no responde a «desde qué
// versión está este cambio». Se puede deshacer.

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"jighub/internal/campoerr"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// MaxWithdrawReason es lo que puede medir el motivo, en caracteres.
const MaxWithdrawReason = 500

// Withdraw retira la versión publicada tag. Quien llama ya comprobó que puede hacer land; con un nombre protegido hace falta
// además poder mantenerlo.
func (s *Service) Withdraw(ctx context.Context, p store.Project, who trunks.Actor, tag, reason string) (Release, error) {
	reason = strings.Join(strings.Fields(reason), " ")
	switch {
	case reason == "":
		return Release{}, badEntregaA(campoerr.Dato{Field: "reason", Min: 1, Max: MaxWithdrawReason}, textos.EntregaCDiPorQueSeRetira.T)
	case utf8.RuneCountInString(reason) > MaxWithdrawReason:
		return Release{}, badEntregaA(campoerr.Dato{Field: "reason", Min: 1, Max: MaxWithdrawReason}, func(ctx context.Context) string { return textos.EntregaCMotivoLargo.T(ctx, MaxWithdrawReason) })
	}
	var done *Release
	defer s.tellWithdrawn(ctx, p, who, &done, false)() // antes que los candados: se avisa ya sin ellos
	defer s.lockTag(p.ID, tag)()
	rel, err := s.Get(ctx, p.ID, tag)
	if err != nil {
		return Release{}, err
	}
	if rel.Draft {
		return Release{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaCBorradorNoSeRetira.T(ctx, tag) })
	}
	if err := s.guardPublished(ctx, p, who, rel); err != nil {
		return Release{}, err
	}
	s.latest.Lock()
	defer s.latest.Unlock()
	row, err := s.q.WithdrawRelease(ctx, store.WithdrawReleaseParams{ID: rel.ID, Reason: reason})
	if errors.Is(err, pgx.ErrNoRows) {
		return Release{}, ErrNotFound
	}
	if err != nil {
		return Release{}, err
	}
	out := fromRow(row)
	done = &out
	return out, nil
}

// tellWithdrawn devuelve lo que hay que llamar al salir: avisa de *done, si se llegó a cambiar.
func (s *Service) tellWithdrawn(ctx context.Context, p store.Project, who trunks.Actor, done **Release, restored bool) func() {
	return func() {
		if *done != nil && s.OnWithdraw != nil {
			s.OnWithdraw(ctx, p, **done, who.Name, restored)
		}
	}
}

// Restore vuelve a ofrecer una versión retirada. La marca de «la última» no vuelve: manda el número de versión. Solo una
// persona: retirar frena lo que se baja y lo que despliega un entorno que exige versión, y un agente puede frenar, no soltar.
func (s *Service) Restore(ctx context.Context, p store.Project, who trunks.Actor, tag string) (Release, error) {
	if who.Kind == "agent" {
		return Release{}, textos.EntregaFFijo(&Error{Msg: textos.EntregaCAgenteNoReofrece.En(idioma.ES), Forbidden: true}, textos.EntregaCAgenteNoReofrece)
	}
	var done *Release
	defer s.tellWithdrawn(ctx, p, who, &done, true)()
	defer s.lockTag(p.ID, tag)()
	rel, err := s.Get(ctx, p.ID, tag)
	if err != nil {
		return Release{}, err
	}
	if rel.Withdrawn.IsZero() {
		return Release{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaCNoEstaRetirada.T(ctx, tag) })
	}
	if err := s.guardPublished(ctx, p, who, rel); err != nil {
		return Release{}, err
	}
	row, err := s.q.RestoreRelease(ctx, rel.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Release{}, ErrNotFound
	}
	if err != nil {
		return Release{}, err
	}
	out := fromRow(row)
	done = &out
	return out, nil
}
