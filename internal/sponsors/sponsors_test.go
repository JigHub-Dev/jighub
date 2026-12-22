package sponsors_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/sponsors"
	"jighub/internal/store"
)

func TestParseAndFormatAmount(t *testing.T) {
	ok := []struct {
		in, cur string
		want    int64
	}{{"12", "USD", 1200}, {"12.5", "USD", 1250}, {"12,50", "EUR", 1250}, {"0,05", "USD", 5}, {" 7 ", "MXN", 700}, {"1500", "JPY", 1500}, {"12.", "USD", 1200}}
	for _, c := range ok {
		got, err := sponsors.ParseAmount(c.in, c.cur)
		if err != nil || got != c.want {
			t.Errorf("ParseAmount(%q,%s) = %d, %v; quiero %d", c.in, c.cur, got, err, c.want)
		}
	}
	for _, in := range []string{"", "0", "0,00", "-5", "1.234,50", "12.345", "abc", "1e3", "12 USD", "1000001", "."} {
		if _, err := sponsors.ParseAmount(in, "USD"); err == nil {
			t.Errorf("ParseAmount(%q) debería fallar", in)
		}
	}
	if _, err := sponsors.ParseAmount("1500,5", "JPY"); err == nil {
		t.Error("el yen no tiene decimales")
	}
	if got := sponsors.FormatAmount(1250, "USD"); got != "12,50 USD" {
		t.Errorf("FormatAmount = %q", got)
	}
	if got := sponsors.FormatAmount(5, "EUR"); got != "0,05 EUR" {
		t.Errorf("FormatAmount = %q", got)
	}
	if got := sponsors.FormatAmount(1500, "JPY"); got != "1500 JPY" {
		t.Errorf("FormatAmount = %q", got)
	}
	if got := sponsors.InputAmount(1250, "USD"); got != "12,50" {
		t.Errorf("InputAmount = %q", got)
	}
}

func TestTestProviderMovesNoMoney(t *testing.T) {
	var p sponsors.PaymentProvider = sponsors.TestProvider{}
	if !p.Simulated() || p.Name() != "prueba" {
		t.Fatal("el proveedor de pruebas es simulado")
	}
	r, err := p.Commit(context.Background(), sponsors.Commitment{AmountMinor: 100, Currency: "USD"})
	if err != nil || !strings.HasPrefix(r.Ref, "simulado-") {
		t.Fatalf("referencia: %q %v", r.Ref, err)
	}
}

type fixture struct {
	ctx            context.Context
	svc            *sponsors.Service
	q              store.Querier
	ana, beto, bot store.User
	org            store.Organization
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	f := &fixture{ctx: ctx, q: q, svc: sponsors.New(pool, q)}
	mk := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: strings.ToUpper(h[:1]) + h[1:]})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	f.ana, f.beto = mk("ana"), mk("beto")
	var err error
	if f.bot, err = q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &f.ana.ID}); err != nil {
		t.Fatal(err)
	}
	if f.org, err = q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) page(t *testing.T, target sponsors.Target, active bool) sponsors.Profile {
	t.Helper()
	p, err := f.svc.Save(f.ctx, target, sponsors.ProfileInput{Active: active, Headline: "Apoya el trabajo", Body: "Mantengo herramientas.", Currency: "EUR",
		Tiers: []sponsors.TierInput{{Name: "Café", AmountMinor: 500}, {Name: "Almuerzo", Description: "Una vez al mes", AmountMinor: 2000}}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPageTiersAndValidation(t *testing.T) {
	f := newFixture(t)
	if _, ok, _ := f.svc.ProfileOf(f.ctx, sponsors.Target{User: &f.ana}); ok {
		t.Fatal("sin página todavía")
	}
	p := f.page(t, sponsors.Target{User: &f.ana}, true)
	if !p.Active || p.Currency != "EUR" || len(p.Tiers) != 2 || p.Tiers[0].Name != "Café" || p.Tiers[1].AmountMinor != 2000 {
		t.Fatalf("página: %+v", p)
	}
	// Guardar de nuevo reemplaza los niveles; sigue siendo la misma página.
	p2, err := f.svc.Save(f.ctx, sponsors.Target{User: &f.ana}, sponsors.ProfileInput{Active: false, Currency: "USD", Tiers: []sponsors.TierInput{{Name: "Solo uno", AmountMinor: 100}}})
	if err != nil || p2.ID != p.ID || p2.Active || len(p2.Tiers) != 1 {
		t.Fatalf("reemplazo: %+v %v", p2, err)
	}
	bad := []sponsors.ProfileInput{
		{Currency: "XXX"},
		{Currency: "USD", Tiers: []sponsors.TierInput{{Name: "", AmountMinor: 100}}},
		{Currency: "USD", Tiers: []sponsors.TierInput{{Name: "x", AmountMinor: 0}}},
		{Currency: "USD", Tiers: make([]sponsors.TierInput, sponsors.MaxTiers+1)},
		{Currency: "USD", Headline: strings.Repeat("a", 121)},
	}
	for i, in := range bad {
		if _, err := f.svc.Save(f.ctx, sponsors.Target{User: &f.ana}, in); err == nil || !sponsors.IsUser(err) {
			t.Errorf("entrada inválida %d debería dar un error para la persona: %v", i, err)
		}
	}
	// Un agente no tiene página; su responsable sí.
	if _, err := f.svc.Save(f.ctx, sponsors.Target{User: &f.bot}, sponsors.ProfileInput{Currency: "USD"}); err != sponsors.ErrAgent {
		t.Errorf("un agente no recibe patrocinio: %v", err)
	}
	if _, ok, _ := f.svc.ProfileOf(f.ctx, sponsors.Target{User: &f.bot}); ok {
		t.Error("no debe haberse creado página para el agente")
	}
	// Una organización también puede.
	op := f.page(t, sponsors.Target{Org: &f.org}, true)
	if op.OrgID == nil || op.UserID != nil {
		t.Fatalf("página de organización: %+v", op)
	}
}

func TestSponsorIsSimulatedAndRules(t *testing.T) {
	f := newFixture(t)
	p := f.page(t, sponsors.Target{User: &f.ana}, true)
	cafe := p.Tiers[0]
	in := sponsors.SponsorInput{Sponsor: f.beto, ProfileID: p.ID, TierID: &cafe.ID, Period: sponsors.PeriodMonthly, Privacy: sponsors.Public, Message: "Gracias", Target: "@ana"}

	sp, err := f.svc.Sponsor(f.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if sp.State != sponsors.StateSimulated || sp.Provider != "prueba" || !strings.HasPrefix(sp.ProviderRef, "simulado-") || sp.AmountMinor != 500 || sp.Currency != "EUR" || sp.TierName != "Café" {
		t.Fatalf("el compromiso es simulado y copia nivel y monto: %+v", sp)
	}
	// Un segundo compromiso con la misma página reemplaza al primero.
	in2 := in
	in2.TierID, in2.AmountMinor, in2.Period, in2.Privacy = nil, 1234, sponsors.PeriodYearly, sponsors.Anonymous
	sp2, err := f.svc.Sponsor(f.ctx, in2)
	if err != nil || sp2.AmountMinor != 1234 || sp2.Period != "anual" || sp2.TierName != "" {
		t.Fatalf("monto libre: %+v %v", sp2, err)
	}
	made, _ := f.svc.Made(f.ctx, f.beto.ID)
	if len(made) != 2 || made[0].State != "simulado" || made[1].State != "cancelado" || made[0].TargetHandle != "ana" {
		t.Fatalf("uno vigente y uno cancelado: %+v", made)
	}
	// Reglas.
	check := func(name string, in sponsors.SponsorInput, want error) {
		t.Helper()
		if _, err := f.svc.Sponsor(f.ctx, in); err != want {
			t.Errorf("%s: %v, quiero %v", name, err, want)
		}
	}
	agent := in
	agent.Sponsor = f.bot
	check("un agente no patrocina", agent, sponsors.ErrAgent)
	self := in
	self.Sponsor = f.ana
	check("nadie se patrocina a sí mismo", self, sponsors.ErrSelf)
	noAmount := in2
	noAmount.AmountMinor = 0
	check("sin nivel ni monto", noAmount, sponsors.ErrAmount)
	big := in2
	big.AmountMinor = sponsors.MaxMinor + 1
	check("sobre el tope", big, sponsors.ErrAmount)
	per := in
	per.Period = "semanal"
	check("periodicidad", per, sponsors.ErrPeriod)
	pri := in
	pri.Privacy = "secreto"
	check("privacidad", pri, sponsors.ErrPrivacy)
	other := p.Tiers[0]
	other.ID = f.ana.ID // un id que no es de ningún nivel
	notTier := in
	notTier.TierID = &other.ID
	check("nivel ajeno", notTier, sponsors.ErrTier)
	long := in
	long.Message = strings.Repeat("a", 281)
	check("mensaje largo", long, sponsors.ErrText)
	// Una página inactiva no recibe.
	f.page(t, sponsors.Target{User: &f.ana}, false)
	check("página inactiva", in, sponsors.ErrInactive)
}

type realProvider struct{ sponsors.TestProvider }

func (realProvider) Simulated() bool { return false }

func TestRealProviderIsRefusedUntilItExists(t *testing.T) {
	f := newFixture(t)
	p := f.page(t, sponsors.Target{User: &f.ana}, true)
	svc := f.svc.WithProvider(realProvider{})
	_, err := svc.Sponsor(f.ctx, sponsors.SponsorInput{Sponsor: f.beto, ProfileID: p.ID, TierID: &p.Tiers[0].ID, Period: sponsors.PeriodOnce, Privacy: sponsors.Public})
	if err != sponsors.ErrReal {
		t.Fatalf("un proveedor que no es simulado no se usa: %v", err)
	}
}

func TestPublicListRespectsAnonymousAndHidden(t *testing.T) {
	f := newFixture(t)
	p := f.page(t, sponsors.Target{User: &f.ana}, true)
	cleo, _ := f.q.CreateUser(f.ctx, store.CreateUserParams{Handle: "cleo", DisplayName: "Cleo"})
	dana, _ := f.q.CreateUser(f.ctx, store.CreateUserParams{Handle: "dana", DisplayName: "Dana"})
	for _, c := range []struct {
		u    store.User
		priv string
	}{{f.beto, sponsors.Public}, {cleo, sponsors.Anonymous}, {dana, sponsors.Public}} {
		if _, err := f.svc.Sponsor(f.ctx, sponsors.SponsorInput{Sponsor: c.u, ProfileID: p.ID, TierID: &p.Tiers[1].ID, Period: sponsors.PeriodMonthly, Privacy: c.priv}); err != nil {
			t.Fatal(err)
		}
	}
	// Dana oculta su perfil: pidió ser pública, pero no se la nombra.
	if err := f.q.SetUserProfileFlags(f.ctx, store.SetUserProfileFlagsParams{ID: dana.ID, ProfileHidden: true}); err != nil {
		t.Fatal(err)
	}
	pub, err := f.svc.Public(f.ctx, p.ID)
	if err != nil || len(pub.Named) != 1 || pub.Named[0].Handle != "beto" || pub.Named[0].Tier != "Almuerzo" || pub.Anonymous != 2 || pub.Total() != 3 {
		t.Fatalf("lista pública: %+v %v", pub, err)
	}
	// Quien gestiona la página las ve todas.
	if all, _ := f.svc.Received(f.ctx, p.ID); len(all) != 3 {
		t.Fatalf("recibidos: %d", len(all))
	}
	// Cancelar saca de la lista; no se puede cancelar lo ajeno.
	live, _ := f.q.GetLiveSponsorship(f.ctx, store.GetLiveSponsorshipParams{SponsorID: f.beto.ID, ProfileID: p.ID})
	if _, err := f.svc.Cancel(f.ctx, cleo, live.ID); err != sponsors.ErrNotFound {
		t.Errorf("cancelar lo ajeno: %v", err)
	}
	if done, err := f.svc.Cancel(f.ctx, f.beto, live.ID); err != nil || done.State != sponsors.StateCancelled {
		t.Fatalf("cancelar: %+v %v", done, err)
	}
	if _, err := f.svc.Cancel(f.ctx, f.beto, live.ID); err != nil { // idempotente
		t.Errorf("cancelar dos veces no falla: %v", err)
	}
	if pub, _ = f.svc.Public(f.ctx, p.ID); pub.Total() != 2 || len(pub.Named) != 0 {
		t.Fatalf("tras cancelar: %+v", pub)
	}
}
