package community

import (
	"context"
	"errors"
	"regexp"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Interruptor general de un proyecto (COMUNIDAD §6.2 y §6.9). Es la política de entrada de quien no es del proyecto: quién propone,
// si hace falta una issue aceptada, y si pueden abrir discusiones y comentar. Quien tiene un rol en el proyecto no la sufre nunca.
const (
	WhoClosed = "cerrado"                 // nadie de fuera propone
	WhoHumans = "humanos"                 // solo personas
	WhoAgents = "agentes-con-responsable" // personas y agentes que responden ante alguien (valor por defecto, decisión 1)
	WhoOpen   = "abierto"                 // también agentes que no declaran responsable; los cupos siguen aplicando a su cuenta
)

// WhoOption es una opción de quién propone, como se ofrece en el formulario.
type WhoOption struct{ Key, Label, Help string }

// whoTexts son el nombre y la ayuda de cada opción.
var whoTexts = map[string][2]idioma.Texto{
	WhoClosed: {textos.ComunidadDominioNadieDeFuera, textos.ComunidadDominioNadieDeFueraAyuda},
	WhoHumans: {textos.ComunidadDominioSoloPersonas, textos.ComunidadDominioSoloPersonasAyuda},
	WhoAgents: {textos.ComunidadDominioConResponsable, textos.ComunidadDominioConResponsableAyuda},
	WhoOpen:   {textos.ComunidadDominioCualquiera, textos.ComunidadDominioCualquieraAyuda},
}

func whoOption(key string) WhoOption {
	t := whoTexts[key]
	return WhoOption{key, t[0].En(idioma.ES), t[1].En(idioma.ES)}
}

// WhoOptions, de más cerrada a más abierta.
var WhoOptions = []WhoOption{whoOption(WhoClosed), whoOption(WhoHumans), whoOption(WhoAgents), whoOption(WhoOpen)}

// LabelIn es Label en el idioma de ctx.
func (o WhoOption) LabelIn(ctx context.Context) string {
	if t, ok := whoTexts[o.Key]; ok {
		return t[0].T(ctx)
	}
	return o.Label
}

// HelpIn es Help en el idioma de ctx.
func (o WhoOption) HelpIn(ctx context.Context) string {
	if t, ok := whoTexts[o.Key]; ok {
		return t[1].T(ctx)
	}
	return o.Help
}

// Policy es la política de entrada de un proyecto.
type Policy struct {
	ProposalsWho          string
	RequiresAcceptedIssue bool
	DiscussionsNonMembers bool
	CommentsNonMembers    bool
	Customized            bool // hay una fila: alguien la tocó
}

// DefaultPolicy es la de un proyecto que nadie ajustó.
func DefaultPolicy() Policy {
	return Policy{ProposalsWho: WhoAgents, DiscussionsNonMembers: true, CommentsNonMembers: true}
}

// SwitchedOff dice si la política corta todo lo de fuera: ni propuestas, ni discusiones, ni comentarios.
func (p Policy) SwitchedOff() bool {
	return p.ProposalsWho == WhoClosed && !p.DiscussionsNonMembers && !p.CommentsNonMembers
}

// OutsideDiscussions dice si quien no es del proyecto puede abrir discusiones: apagar los comentarios también las cierra.
func (p Policy) OutsideDiscussions() bool { return p.DiscussionsNonMembers && p.CommentsNonMembers }

// OffPolicy es lo que hace el botón de apagar: nada de fuera hasta que quien mantiene lo vuelva a abrir.
func OffPolicy() Policy {
	return Policy{ProposalsWho: WhoClosed, RequiresAcceptedIssue: false, DiscussionsNonMembers: false, CommentsNonMembers: false}
}

// WhoLabel es el nombre de una opción.
func WhoLabel(k string) string {
	for _, o := range WhoOptions {
		if o.Key == k {
			return o.Label
		}
	}
	return k
}

func validWho(k string) bool {
	for _, o := range WhoOptions {
		if o.Key == k {
			return true
		}
	}
	return false
}

// PolicyOf lee la política de un proyecto; sin fila, la de por defecto.
func (s *Service) PolicyOf(ctx context.Context, projectID uuid.UUID) (Policy, error) {
	r, err := s.q.GetProjectInteraction(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultPolicy(), nil
	}
	if err != nil {
		return Policy{}, err
	}
	return Policy{ProposalsWho: r.ProposalsWho, RequiresAcceptedIssue: r.RequiresAcceptedIssue, DiscussionsNonMembers: r.DiscussionsNonMembers, CommentsNonMembers: r.CommentsNonMembers}.marked(), nil
}

// marked dice si la política se aparta de la de por defecto: la fila puede existir solo por los topes de abiertos.
func (p Policy) marked() Policy {
	p.Customized = false
	p.Customized = p != DefaultPolicy()
	return p
}

// SetPolicy guarda la política. Quien llama ya comprobó que es una persona con rol de mantenedor o más.
func (s *Service) SetPolicy(ctx context.Context, p store.Project, by store.User, in Policy) (Policy, error) {
	if by.Kind == "agent" {
		return Policy{}, userError{textos.ComunidadDominioInterruptorPersonas}
	}
	if !validWho(in.ProposalsWho) {
		return Policy{}, ErrBadInput
	}
	r, err := s.q.SetProjectInteraction(ctx, store.SetProjectInteractionParams{
		ProjectID: p.ID, ProposalsWho: in.ProposalsWho, RequiresAcceptedIssue: in.RequiresAcceptedIssue,
		DiscussionsNonMembers: in.DiscussionsNonMembers, CommentsNonMembers: in.CommentsNonMembers, UpdatedBy: &by.ID,
	})
	if err != nil {
		return Policy{}, err
	}
	return Policy{ProposalsWho: r.ProposalsWho, RequiresAcceptedIssue: r.RequiresAcceptedIssue, DiscussionsNonMembers: r.DiscussionsNonMembers, CommentsNonMembers: r.CommentsNonMembers}.marked(), nil
}

// checkPolicy aplica la política a quien no es del proyecto.
func (s *Service) checkPolicy(ctx context.Context, p store.Project, u store.User, act Action) error {
	pol, err := s.PolicyOf(ctx, p.ID)
	if err != nil {
		return err
	}
	switch act {
	case ActPropose:
		switch {
		case pol.ProposalsWho == WhoClosed:
			return gateErr(CodeParticipationClosed, textos.ComunidadDominioSinPropuestasFuera)
		case pol.ProposalsWho == WhoHumans && u.Kind == "agent":
			return gateErr(CodeParticipationClosed, textos.ComunidadDominioSoloPropuestasPersonas)
		}
	case ActDiscussion:
		if !pol.OutsideDiscussions() {
			return gateErr(CodeParticipationClosed, textos.ComunidadDominioDiscusionesSoloProyecto)
		}
	case ActComment:
		if !pol.CommentsNonMembers {
			return gateErr(CodeParticipationClosed, textos.ComunidadDominioComentariosSoloProyecto)
		}
	}
	return nil
}

// AgentsWithoutResponsibleOK dice si el proyecto acepta propuestas de agentes que no declaran responsable.
func (s *Service) AgentsWithoutResponsibleOK(ctx context.Context, projectID uuid.UUID) bool {
	pol, err := s.PolicyOf(ctx, projectID)
	return err == nil && pol.ProposalsWho == WhoOpen
}

var issueRef = regexp.MustCompile(`(?:^|[^\w&/#])#(\d{1,9})\b`)

// CheckProposalIssue aplica «exige issue aceptada» a una propuesta de quien no es del proyecto: el título o la descripción deben
// nombrar (#N) una issue que quien mantiene marcó como aceptada.
func (s *Service) CheckProposalIssue(ctx context.Context, p store.Project, u store.User, text string) error {
	pol, err := s.PolicyOf(ctx, p.ID)
	if err != nil || !pol.RequiresAcceptedIssue {
		return err
	}
	if member, maintainer := s.accessOf(ctx, u, p); member || maintainer {
		return nil
	}
	var nums []int32
	for _, m := range issueRef.FindAllStringSubmatch(text, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil {
			nums = append(nums, int32(n))
		}
	}
	if len(nums) > 0 {
		ok, err := s.q.HasAcceptedIssue(ctx, store.HasAcceptedIssueParams{ProjectID: p.ID, Column2: nums})
		if err != nil || ok {
			return err
		}
	}
	return userError{textos.ComunidadDominioIssueAceptada}
}
