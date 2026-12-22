package codesearch

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// turns arma una cola y devuelve cómo pedir turno sin esperar a que llegue, cuántos esperan y a quién le va tocando.
func turns(t *testing.T) (l *line, ask func(uuid.UUID), waiting func(int), served chan uuid.UUID, dones chan func()) {
	l = &line{running: map[uuid.UUID]bool{}}
	served, dones = make(chan uuid.UUID, 64), make(chan func(), 64)
	ask = func(who uuid.UUID) {
		go func() {
			done, ok := l.wait(context.Background(), who, 1)
			if !ok {
				served <- uuid.Nil
				return
			}
			served <- who
			dones <- done
		}()
	}
	waiting = func(n int) {
		for {
			l.mu.Lock()
			have := len(l.queue)
			l.mu.Unlock()
			if have == n {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}
	return l, ask, waiting, served, dones
}

// Quien ha gastado menos va primero aunque haya llegado antes que las ocho que ocupan el turno, y ellas pasan después.
func TestVisitorWhoSpentLittleGoesNext(t *testing.T) {
	l, ask, waiting, served, dones := turns(t)
	heavy := make([]uuid.UUID, 8)
	for i := range heavy {
		heavy[i] = uuid.New()
	}
	first, ok := l.wait(context.Background(), heavy[0], 1)
	if !ok {
		t.Fatal("sin nadie, no dio turno")
	}
	l.mu.Lock()
	for _, who := range heavy {
		l.used[who] = VisitorSearchTime
	}
	l.mu.Unlock()
	visitor := uuid.New()
	ask(visitor)
	waiting(1)
	for i, who := range heavy {
		ask(who)
		waiting(i + 2)
	}
	first()
	if who := <-served; who != visitor {
		t.Fatalf("la visita no fue la siguiente: %v", who)
	}
	(<-dones)()
	for range heavy {
		if who := <-served; who == uuid.Nil {
			t.Fatal("una de las que esperaban se quedó sin turno")
		}
		(<-dones)()
	}
	if len(l.running) != 0 || len(l.queue) != 0 || l.used != nil {
		t.Fatalf("quedó algo: %d en marcha, %d esperando, %d recordadas", len(l.running), len(l.queue), len(l.used))
	}
}

// A igualdad va primero quien acaba de llegar.
func TestVisitorTurnNewestFirstWhenEqual(t *testing.T) {
	l, ask, waiting, served, dones := turns(t)
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	first, ok := l.wait(context.Background(), a, 1)
	if !ok {
		t.Fatal("sin nadie, no dio turno")
	}
	ask(b)
	waiting(1)
	ask(c)
	waiting(2)
	first()
	if who := <-served; who != c {
		t.Fatalf("no fue primero quien acababa de llegar: %v", who)
	}
	(<-dones)()
	if who := <-served; who != b {
		t.Fatalf("turno de %v", who)
	}
	(<-dones)()
}

// Ocho direcciones con búsquedas instantáneas, siempre con otra esperando, no dejan para siempre atrás a quien gastó más.
func TestCheapVisitorFloodStarvesNobody(t *testing.T) {
	l, ask, waiting, served, dones := turns(t)
	flood := make([]uuid.UUID, 8)
	for i := range flood {
		flood[i] = uuid.New()
	}
	done, ok := l.wait(context.Background(), flood[0], 1)
	if !ok {
		t.Fatal("sin nadie, no dio turno")
	}
	visitor := uuid.New()
	l.mu.Lock()
	l.used[visitor] = VisitorSearchTime
	l.mu.Unlock()
	ask(visitor)
	waiting(1)
	for i, who := range flood {
		ask(who)
		waiting(i + 2)
	}
	limit := len(flood) * (int(VisitorSearchTime/minTurn) + 2)
	for turn := 0; ; turn++ {
		if turn > limit {
			t.Fatalf("la visita no llega tras %d turnos", turn)
		}
		done()
		who := <-served
		done = <-dones
		if who == visitor {
			break
		}
		ask(who)
		waiting(len(flood) + 1)
	}
	done()
	for range flood {
		<-served
		(<-dones)()
	}
}

// El plazo de una visita es más corto que el de quien tiene cuenta.
func TestVisitorSearchHasAShorterDeadline(t *testing.T) {
	ctx := context.WithValue(context.Background(), heldKey{}, &held{visitor: true})
	if got := timeLeft(ctx); got != VisitorSearchTime {
		t.Fatalf("plazo de visita %v", got)
	}
	if got := timeLeft(context.WithValue(context.Background(), heldKey{}, &held{})); got != maxSearchTime {
		t.Fatalf("plazo con cuenta %v", got)
	}
}

// Con la cola llena la siguiente visita no espera, y quien tiene cuenta no pasa por ella.
func TestFullVisitorLineRefusesTheNextButNotAnAccount(t *testing.T) {
	l, ask, waiting, served, dones := turns(t)
	first, ok := l.wait(context.Background(), uuid.New(), 1)
	if !ok {
		t.Fatal("sin nadie, no dio turno")
	}
	for i := range VisitorQueue {
		ask(uuid.New())
		waiting(i + 1)
	}
	if _, ok := l.wait(context.Background(), uuid.New(), 1); ok {
		t.Fatal("entró con la cola llena")
	}
	account := Enter(member(uuid.New()))
	defer Leave(account)
	if err := Refused(account); err != nil {
		t.Fatalf("la cuenta no busca: %v", err)
	}
	first()
	for range VisitorQueue {
		<-served
		(<-dones)()
	}
}
