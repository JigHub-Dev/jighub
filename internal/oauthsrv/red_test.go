package oauthsrv_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/oauthsrv"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Los límites por dirección que se cuentan en la base: las de un mismo /64 son una sola, y una IPv4 escrita como IPv6 es esa IPv4.
func TestPerAddressCountsInTheDatabaseUseTheNetwork(t *testing.T) {
	e := newEnv(t)
	jig, err := e.q.GetOAuthAppByClientID(e.ctx, oauthsrv.ClientJig)
	if err != nil {
		t.Fatal(err)
	}
	for i, ip := range []string{"2001:db8:1:2::1", "2001:db8:1:2:ffff::9", "2001:db8:1:3::1", "203.0.113.7", "sin dirección"} {
		if _, err := e.q.CreateOAuthApp(e.ctx, store.CreateOAuthAppParams{ClientID: fmt.Sprintf("prueba-%d", i), Name: "Prueba", Dynamic: true,
			RegisteredIp: ip, RedirectUris: []string{redirect}, Scopes: []string{"read:user"}}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.CreateDeviceCode(e.ctx, store.CreateDeviceCodeParams{DeviceHash: []byte{1, byte(i)}, UserHash: []byte{2, byte(i)}, AppID: jig.ID,
			Jkt: "jkt", PublicJwk: []byte("{}"), Ip: ip, Audience: "jigd", ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true},
			IntervalS: 5}); err != nil {
			t.Fatal(err)
		}
	}
	for ip, want := range map[string]int32{"2001:db8:1:2::abcd": 2, "2001:db8:1:3::2": 1, "::ffff:203.0.113.7": 1, "203.0.113.8": 0, "sin dirección": 1} {
		apps, err := e.q.CountRecentDynamicOAuthApps(e.ctx, tope.OriginKey(ip))
		if err != nil {
			t.Fatal(err)
		}
		codes, err := e.q.CountPendingDeviceCodesFromIP(e.ctx, tope.OriginKey(ip))
		if err != nil {
			t.Fatal(err)
		}
		if apps != want || codes != want {
			t.Errorf("%s: %d aplicaciones y %d códigos, se esperaban %d", ip, apps, codes, want)
		}
	}
}
