// Package sponsors es el patrocinio de jighub: solo el modelo y la interfaz, sin pagos reales. Una persona o una organización
// activa su página (texto y niveles con monto sugerido) y otras personas registran un compromiso. El proveedor de pagos es una
// interfaz (PaymentProvider) con una sola implementación, la de pruebas, que no mueve dinero: todo compromiso queda en estado
// «simulado» y la interfaz lo rotula así. No hay tarjetas ni datos de pago en ninguna parte.
//
// Un agente no patrocina ni recibe patrocinio: lo recibe quien responde por él.
package sponsors

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/store"
)

// Errores que la capa web muestra tal cual.
var (
	ErrPrivateOrg  = userError("esta organización es privada: no puede tener una página de patrocinio activa")
	ErrAgent       = userError("un agente no patrocina ni recibe patrocinio: lo recibe quien responde por él")
	ErrSelf        = userError("no puedes patrocinarte a ti mismo")
	ErrInactive    = userError("esa página de patrocinio no está activa")
	ErrAmount      = userError("el monto no es válido: un número mayor que cero, con los decimales de la moneda y sin separador de miles")
	ErrCurrency    = userError("esa moneda no está entre las admitidas")
	ErrPeriod      = userError("la periodicidad debe ser única, mensual o anual")
	ErrPrivacy     = userError("la privacidad debe ser pública o anónima")
	ErrTier        = userError("ese nivel no existe en esta página")
	ErrText        = userError("el texto es demasiado largo")
	ErrTierName    = userError("cada nivel necesita un nombre de hasta 40 caracteres y un monto mayor que cero")
	ErrTooManyTier = userError("una página tiene hasta 6 niveles")
	ErrNotFound    = userError("no existe")
	ErrNeedAccount = userError("hace falta una cuenta de persona")
	ErrReal        = userError("el pago real todavía no existe: solo hay compromisos simulados")
)

type userError string

func (e userError) Error() string { return string(e) }

// IsUser dice si el error es un mensaje para la persona y no un fallo del servidor.
func IsUser(err error) bool {
	var u userError
	return errors.As(err, &u)
}

// Periodicidades, privacidades y estados.
const (
	PeriodOnce    = "unica"
	PeriodMonthly = "mensual"
	PeriodYearly  = "anual"

	Public    = "publico"
	Anonymous = "anonimo"

	StateSimulated = "simulado"
	StateCancelled = "cancelado"

	MaxTiers = 6
)

// Service reúne la base de datos y el proveedor de pagos.
type Service struct {
	pool *pgxpool.Pool
	q    store.Querier
	prov PaymentProvider
	now  func() time.Time
}

// New crea el servicio con el proveedor de pruebas. Es el único que existe.
func New(pool *pgxpool.Pool, q store.Querier) *Service {
	return &Service{pool: pool, q: q, prov: TestProvider{}, now: time.Now}
}

// WithProvider cambia el proveedor. Un proveedor que no sea simulado se rechaza al comprometer (ErrReal).
func (s *Service) WithProvider(p PaymentProvider) *Service { s.prov = p; return s }

// Provider es el proveedor en uso (la interfaz lo rotula «simulado» si Simulated()).
func (s *Service) Provider() PaymentProvider { return s.prov }

// Target es a quién se patrocina: una persona o una organización.
type Target struct {
	User *store.User
	Org  *store.Organization
}

// Label es el nombre para mostrar.
func (t Target) Label() string {
	if t.Org != nil {
		return t.Org.Name
	}
	return t.User.DisplayName
}

// Profile es una página de patrocinio con sus niveles.
type Profile struct {
	store.SponsorProfile
	Tiers []store.SponsorTier
}

// ProfileOf lee la página de una persona u organización. ok=false si todavía no la creó.
func (s *Service) ProfileOf(ctx context.Context, t Target) (Profile, bool, error) {
	var sp store.SponsorProfile
	var err error
	switch {
	case t.Org != nil:
		sp, err = s.q.GetSponsorProfileOfOrg(ctx, &t.Org.ID)
	case t.User != nil:
		sp, err = s.q.GetSponsorProfileOfUser(ctx, &t.User.ID)
	default:
		return Profile{}, false, ErrNotFound
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, false, nil
	}
	if err != nil {
		return Profile{}, false, err
	}
	tiers, err := s.q.ListSponsorTiers(ctx, sp.ID)
	return Profile{SponsorProfile: sp, Tiers: tiers}, true, err
}

// ProfileByID lee una página por su id.
func (s *Service) ProfileByID(ctx context.Context, id uuid.UUID) (Profile, error) {
	sp, err := s.q.GetSponsorProfile(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrNotFound
	}
	if err != nil {
		return Profile{}, err
	}
	tiers, err := s.q.ListSponsorTiers(ctx, sp.ID)
	return Profile{SponsorProfile: sp, Tiers: tiers}, err
}

// TierInput es un nivel al guardar la página.
type TierInput struct {
	Name        string
	Description string
	AmountMinor int64
}

// ProfileInput es lo que se guarda de una página.
type ProfileInput struct {
	Active   bool
	Headline string
	Body     string
	Currency string
	Tiers    []TierInput
}

// Save crea o actualiza la página y reemplaza sus niveles (los compromisos ya hechos conservan su copia del nombre y el monto).
// Un agente no tiene página.
func (s *Service) Save(ctx context.Context, t Target, in ProfileInput) (Profile, error) {
	if t.User != nil && t.User.Kind == "agent" {
		return Profile{}, ErrAgent
	}
	in.Headline, in.Body = strings.TrimSpace(in.Headline), strings.TrimSpace(in.Body)
	if utf8.RuneCountInString(in.Headline) > 120 || utf8.RuneCountInString(in.Body) > 2000 {
		return Profile{}, ErrText
	}
	if !ValidCurrency(in.Currency) {
		return Profile{}, ErrCurrency
	}
	if len(in.Tiers) > MaxTiers {
		return Profile{}, ErrTooManyTier
	}
	for i := range in.Tiers {
		n := &in.Tiers[i]
		n.Name, n.Description = strings.TrimSpace(n.Name), strings.TrimSpace(n.Description)
		if n.Name == "" || utf8.RuneCountInString(n.Name) > 40 || n.AmountMinor <= 0 || n.AmountMinor > MaxMinor {
			return Profile{}, ErrTierName
		}
		if utf8.RuneCountInString(n.Description) > 300 {
			return Profile{}, ErrText
		}
	}
	if t.Org != nil && in.Active { // la organización se relee: la que llega puede ser de antes de hacerse privada
		org, err := s.q.GetOrg(ctx, t.Org.ID)
		if err != nil {
			return Profile{}, err
		}
		if org.Private {
			return Profile{}, ErrPrivateOrg
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Profile{}, err
	}
	defer tx.Rollback(ctx)
	q := store.New(tx)
	var sp store.SponsorProfile
	if t.Org != nil {
		sp, err = q.UpsertSponsorProfileOfOrg(ctx, store.UpsertSponsorProfileOfOrgParams{OrgID: &t.Org.ID, Active: in.Active, Headline: in.Headline, Body: in.Body, Currency: in.Currency})
	} else {
		sp, err = q.UpsertSponsorProfileOfUser(ctx, store.UpsertSponsorProfileOfUserParams{UserID: &t.User.ID, Active: in.Active, Headline: in.Headline, Body: in.Body, Currency: in.Currency})
	}
	if err != nil {
		return Profile{}, err
	}
	if err := q.DeleteSponsorTiers(ctx, sp.ID); err != nil {
		return Profile{}, err
	}
	var tiers []store.SponsorTier
	for i, n := range in.Tiers {
		row, err := q.InsertSponsorTier(ctx, store.InsertSponsorTierParams{ProfileID: sp.ID, Position: int32(i), Name: n.Name, Description: n.Description, AmountMinor: n.AmountMinor})
		if err != nil {
			return Profile{}, err
		}
		tiers = append(tiers, row)
	}
	return Profile{SponsorProfile: sp, Tiers: tiers}, tx.Commit(ctx)
}

// SponsorInput es un compromiso nuevo.
type SponsorInput struct {
	Sponsor     store.User
	ProfileID   uuid.UUID
	TierID      *uuid.UUID
	AmountMinor int64 // 0: el del nivel
	Period      string
	Privacy     string
	Message     string
	Target      string // «@usuario» u organización, para el proveedor
}

// Sponsor registra un compromiso simulado. Si la persona ya tenía uno vigente con esa página lo reemplaza. No mueve dinero.
func (s *Service) Sponsor(ctx context.Context, in SponsorInput) (store.Sponsorship, error) {
	if in.Sponsor.Kind == "agent" {
		return store.Sponsorship{}, ErrAgent
	}
	if !s.prov.Simulated() {
		return store.Sponsorship{}, ErrReal
	}
	p, err := s.ProfileByID(ctx, in.ProfileID)
	if err != nil {
		return store.Sponsorship{}, err
	}
	if !p.Active {
		return store.Sponsorship{}, ErrInactive
	}
	if p.UserID != nil && *p.UserID == in.Sponsor.ID {
		return store.Sponsorship{}, ErrSelf
	}
	switch in.Period {
	case PeriodOnce, PeriodMonthly, PeriodYearly:
	default:
		return store.Sponsorship{}, ErrPeriod
	}
	switch in.Privacy {
	case Public, Anonymous:
	default:
		return store.Sponsorship{}, ErrPrivacy
	}
	in.Message = strings.TrimSpace(in.Message)
	if utf8.RuneCountInString(in.Message) > 280 {
		return store.Sponsorship{}, ErrText
	}
	amount, tierName := in.AmountMinor, ""
	var tierID *uuid.UUID
	if in.TierID != nil {
		found := false
		for _, t := range p.Tiers {
			if t.ID == *in.TierID {
				found, tierName, tierID = true, t.Name, &t.ID
				if amount == 0 {
					amount = t.AmountMinor
				}
			}
		}
		if !found {
			return store.Sponsorship{}, ErrTier
		}
	}
	if amount <= 0 || amount > MaxMinor {
		return store.Sponsorship{}, ErrAmount
	}
	id := uuid.New()
	rcpt, err := s.prov.Commit(ctx, Commitment{ID: id, Sponsor: in.Sponsor.Handle, Target: in.Target, AmountMinor: amount, Currency: p.Currency, Period: in.Period})
	if err != nil {
		return store.Sponsorship{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return store.Sponsorship{}, err
	}
	defer tx.Rollback(ctx)
	q := store.New(tx)
	if old, err := q.GetLiveSponsorship(ctx, store.GetLiveSponsorshipParams{SponsorID: in.Sponsor.ID, ProfileID: p.ID}); err == nil {
		if _, err := q.CancelSponsorship(ctx, old.ID); err != nil {
			return store.Sponsorship{}, err
		}
		_ = s.prov.Cancel(ctx, old.ProviderRef)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return store.Sponsorship{}, err
	}
	row, err := q.CreateSponsorship(ctx, store.CreateSponsorshipParams{
		SponsorID: in.Sponsor.ID, ProfileID: p.ID, TierID: tierID, TierName: tierName, AmountMinor: amount, Currency: p.Currency,
		Period: in.Period, Privacy: in.Privacy, Message: in.Message, Provider: s.prov.Name(), ProviderRef: rcpt.Ref,
	})
	if err != nil {
		return store.Sponsorship{}, err
	}
	return row, tx.Commit(ctx)
}

// Cancel anula un compromiso propio.
func (s *Service) Cancel(ctx context.Context, sponsor store.User, id uuid.UUID) (store.Sponsorship, error) {
	row, err := s.q.GetSponsorship(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.SponsorID != sponsor.ID) {
		return store.Sponsorship{}, ErrNotFound
	}
	if err != nil {
		return store.Sponsorship{}, err
	}
	done, err := s.q.CancelSponsorship(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, nil // ya estaba cancelado
	}
	if err != nil {
		return store.Sponsorship{}, err
	}
	_ = s.prov.Cancel(ctx, done.ProviderRef)
	return done, nil
}

// Made son los compromisos de una persona, los vigentes primero.
func (s *Service) Made(ctx context.Context, sponsor uuid.UUID) ([]store.ListSponsorshipsMadeRow, error) {
	return s.q.ListSponsorshipsMade(ctx, store.ListSponsorshipsMadeParams{SponsorID: sponsor, Limit: 100})
}

// Received son los compromisos vigentes de una página, también los anónimos: los ve quien la gestiona.
func (s *Service) Received(ctx context.Context, profile uuid.UUID) ([]store.ListSponsorshipsReceivedRow, error) {
	return s.q.ListSponsorshipsReceived(ctx, store.ListSponsorshipsReceivedParams{ProfileID: profile, Limit: 200})
}

// Supporter es quien aparece en la lista pública.
type Supporter struct {
	Handle string
	Name   string
	Tier   string
	Since  time.Time
}

// PublicList es lo que se muestra en público: los patrocinadores que eligieron serlo y cuántos más son anónimos (sin nombre).
type PublicList struct {
	Named     []Supporter
	Anonymous int
}

// Total son todos los compromisos vigentes.
func (p PublicList) Total() int { return len(p.Named) + p.Anonymous }

// Public arma la lista pública de una página. Una cuenta con perfil oculto cuenta como anónima aunque pidiera ser pública.
func (s *Service) Public(ctx context.Context, profile uuid.UUID) (PublicList, error) {
	rows, err := s.Received(ctx, profile)
	if err != nil {
		return PublicList{}, err
	}
	var out PublicList
	for _, r := range rows {
		if r.Privacy == Anonymous || r.SponsorHidden {
			out.Anonymous++
			continue
		}
		out.Named = append(out.Named, Supporter{Handle: r.SponsorHandle, Name: r.SponsorName, Tier: r.TierName, Since: r.CreatedAt.Time})
	}
	return out, nil
}
