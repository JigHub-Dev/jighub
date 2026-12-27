package accounts

// Redes desde las que se usa lo de una organización (docs/diseno/redes-de-organizacion.md). El recorte está en
// authz/redes.go; aquí se guarda la lista, con salidas para que nadie se quede fuera: no se guarda la que deja fuera a quien
// la guarda, y la administración de la instalación la puede quitar, desde la web o con una orden en el servidor.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// maxNetworkText es lo más que puede medir lo escrito en el formulario.
const maxNetworkText = 16 << 10

// ParseNetworks lee una lista de direcciones o rangos, separados por líneas, comas o espacios, y la deja canónica y sin
// repetidos, en el orden escrito. Vacía es vacía: sin límite.
func ParseNetworks(text string) ([]string, error) {
	if len(text) > maxNetworkText {
		return nil, errCon1(KindInvalid, textos.OrgERedesListaLarga, authz.MaxNetworks)
	}
	out := []string{}
	for _, f := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\r' || r == '\n' }) {
		p, err := authz.ParseNetwork(f)
		if err != nil {
			return nil, errVisto(KindInvalid, func(ctx context.Context) string { return textos.OrgERedesNoEs.T(ctx, f, idioma.Mensaje(ctx, err)) })
		}
		// Un rango de todo Internet no limita nada: que se vea como lo que es.
		if p.Bits() == 0 {
			return nil, errCon1(KindInvalid, textos.OrgERedesTodo, f)
		}
		if s := p.String(); !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) > authz.MaxNetworks {
		return nil, errVisto(KindInvalid, func(ctx context.Context) string { return textos.OrgERedesCaben.T(ctx, authz.MaxNetworks, len(out)) })
	}
	return out, nil
}

// NetworksOfOrg son los rangos guardados; ninguno, sin límite.
func NetworksOfOrg(ctx context.Context, q store.Querier, org store.Organization) ([]string, error) {
	n, err := q.GetOrgNetworks(ctx, org.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return n.Cidrs, err
}

// SetOrgNetworks guarda la lista, o la quita si viene vacía. c.IP es la dirección desde la que se guarda, ya decidida por el
// servidor: tiene que estar en la lista.
func (s *Service) SetOrgNetworks(ctx context.Context, c Caller, org store.Organization, text string) error {
	res := authz.OrgRes(org.ID)
	if err := s.must(ctx, c, authz.OrgSettings, res, &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if c.Actor.Token != nil || !c.Actor.IsHuman() {
		return errFijo(KindForbidden, textos.OrgERedesConSesion)
	}
	list, err := ParseNetworks(text)
	if err != nil {
		return err
	}
	if len(list) > 0 {
		addr := authz.ParseClientAddr(c.IP)
		if !addr.IsValid() {
			return errFijo(KindInvalid, textos.OrgERedesSinDireccion)
		}
		if !authz.InNetworks(addr, list) {
			return errCon1[any](KindInvalid, textos.OrgERedesTeDejaFuera, addr)
		}
	}
	can := s.allowed(c, authz.OrgSettings, res, org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		before, err := NetworksOfOrg(ctx, q, org)
		if err != nil || slices.Equal(before, list) {
			return err
		}
		if len(list) == 0 {
			_, err = q.DeleteOrgNetworks(ctx, org.ID)
		} else {
			by := c.Actor.ID
			err = q.UpsertOrgNetworks(ctx, store.UpsertOrgNetworksParams{OrgID: org.ID, Cidrs: list, UpdatedBy: &by})
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgNetworksChanged, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"antes": before, "después": list}}.By(c.Actor)) // idioma: no (auditoría)
	})
}

// RemoveOrgNetworks quita el límite desde la administración de la instalación: la salida de una organización que se quedó
// fuera porque cambiaron sus direcciones.
func (s *Service) RemoveOrgNetworks(ctx context.Context, c Caller, slug string) (store.Organization, error) {
	if err := s.mustAdmin(ctx, c, "organizaciones"); err != nil {
		return store.Organization{}, err
	}
	if c.Actor.Token != nil || !c.Actor.IsHuman() {
		return store.Organization{}, errFijo(KindForbidden, textos.OrgERedesQuitanConSesion)
	}
	org, _, err := s.removeNetworks(ctx, slug, audit.Event{IP: c.IP}.By(c.Actor), map[string]any{})
	return org, err
}

// RemoveOrgNetworksFromServer es RemoveOrgNetworks para la orden `jighub admin redes-quitar`: no hay cuenta que comprobar,
// quien la corre ya manda en el servidor. No la llames desde una petición. Devuelve los rangos que había.
func (s *Service) RemoveOrgNetworksFromServer(ctx context.Context, slug string) (store.Organization, []string, error) {
	return s.removeNetworks(ctx, slug, audit.Event{ActorKind: "system"}, map[string]any{"via": "terminal"})
}

// removeNetworks quita la lista y lo apunta en la auditoría: e trae quién y detail lo que se añade a los rangos de antes.
func (s *Service) removeNetworks(ctx context.Context, slug string, e audit.Event, detail map[string]any) (store.Organization, []string, error) {
	var before []string
	org, err := s.q.GetOrgBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return org, nil, errCon1(KindNotFound, textos.OrgERedesNoHayOrg, slug)
	}
	if err != nil {
		return org, nil, err
	}
	err = s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) (err error) {
		if before, err = NetworksOfOrg(ctx, q, org); err != nil {
			return err
		}
		n, err := q.DeleteOrgNetworks(ctx, org.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return errFijo(KindConflict, textos.OrgERedesSinLimite)
		}
		detail["antes"] = before
		e.OrgID, e.Action, e.ResourceKind, e.ResourceID, e.Detail = &org.ID, audit.OrgNetworksRemovedByAdmin, "org", org.Slug, detail
		return audit.Write(ctx, q, e)
	})
	return org, before, err
}
