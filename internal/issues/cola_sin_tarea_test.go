package issues

import "testing"

func TestWhyNot(t *testing.T) {
	items := []QueueItem{
		{MaxTries: 3, Number: 1, Holder: "otro"},
		{MaxTries: 3, Number: 2, Blocked: true},
		{MaxTries: 3, Number: 3, Blocked: true},
		{MaxTries: 3, Number: 4, Needs: []string{"css"}},
		{MaxTries: 3, Number: 5},
		{MaxTries: 3, Number: 6, Blocked: true},
	}
	got := WhyNot(items, Taker{Agent: "bot", Only: map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true}})
	if len(got) != 3 || got[0].Count != 2 || got[0].Numbers[0] != 2 || got[0].Numbers[1] != 3 {
		t.Fatalf("motivos: %+v", got)
	}
}

// El tope pasado es un motivo, y Misfit solo dice lo que depende de quién pide.
func TestWhyNotCapAndMisfit(t *testing.T) {
	over := QueueItem{Number: 1, MaxTries: 3, Cap: QueueCap{MaxTokens: 10, Tokens: 10}}
	if got := WhyNot([]QueueItem{over}, Taker{Agent: "bot"}); len(got) != 1 || got[0].Reason != "pasaron su tope de tokens o de tiempo" {
		t.Fatalf("tope: %+v", got)
	}
	if got := over.Misfit(Taker{Agent: "bot"}); got != "" {
		t.Fatalf("el tope frena a todos: %q", got)
	}
	if got := (QueueItem{MaxTries: 3, Level: 3}).Misfit(Taker{Agent: "bot", Level: 1}); got == "" {
		t.Fatal("falta el motivo del nivel")
	}
}
