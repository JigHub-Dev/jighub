package auth_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"jighub/internal/auth"
)

// El tope de cuentas se respeta aunque lleguen muchas altas a la vez, y lleno se dice sin mirar la dirección.
func TestTopeDeCuentasConAltasALaVez(t *testing.T) {
	a := newAcct(t)
	ctx := context.Background()
	a.s.MaxAccounts = 4
	if _, err := a.s.LoginWithProfile(ctx, gh("0", "duena"), auth.OAuthData{}, a.opts(auth.SignupOpen)); err != nil {
		t.Fatal(err)
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		made int
		full int
	)
	for i := 1; i <= 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n := strconv.Itoa(i)
			_, err := a.s.LoginWithProfile(ctx, gh(n, "persona-"+n), auth.OAuthData{}, a.opts(auth.SignupOpen))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				made++
			case errors.Is(err, auth.ErrFull):
				full++
			default:
				t.Errorf("alta %s: %v", n, err)
			}
		}()
	}
	wg.Wait()
	var people int
	if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE kind = 'person'`).Scan(&people); err != nil {
		t.Fatal(err)
	}
	if made != 3 || full != 9 || people != 4 {
		t.Fatalf("entraron %d, rechazadas %d, personas %d (tope 4)", made, full, people)
	}
	if _, _, err := a.s.StartEmailCode(ctx, auth.EmailRequest{Purpose: auth.CodeSignup, Email: "nuevo@propio.test", IP: "203.0.113.9"}); !errors.Is(err, auth.ErrFull) {
		t.Errorf("pedir el código con la instalación llena: %v", err)
	}
	// Quien ya tiene cuenta sigue entrando.
	if out, err := a.s.LoginWithProfile(ctx, gh("0", "duena"), auth.OAuthData{}, a.opts(auth.SignupOpen)); err != nil || out.Token == "" {
		t.Errorf("la dueña no entra: %v", err)
	}
}
