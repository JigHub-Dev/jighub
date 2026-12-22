package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

// allTaken dice que cualquier nombre está ocupado.
type allTaken struct{ store.Querier }

func (allTaken) HandleLookalikeExists(context.Context, string) (bool, error) { return true, nil }

// lookalikes es la base para CheckVisibleName: solo sabe qué nombre está ocupado.
type lookalikes struct {
	store.Querier
	taken string
}

func (l *lookalikes) HandleLookalikeExists(_ context.Context, skeleton string) (bool, error) {
	return skeleton == accounts.Skeleton(l.taken), nil
}

func TestImitation(t *testing.T) {
	for _, name := range []string{
		"Ana García", "Иван Петров", "Иван (Ivan)", "Νίκος", "田中JavaScriptの人", "김민수", "محمد", "Yıldız Işık", "Zoë O'Brien", "می‌خواهم",
		"👩‍💻 Ana", "β-tester", "Саша", "Admin de Acme", "β版", "ITшник", "Sistéma", "Mª José", "1º de Acme", "Ana × Luis", "¡Hola!", "中村 Ana", "أحمد", "عبد الله", "יוסי",
	} {
		if why := accounts.Imitation(name); why != "" {
			t.Errorf("%q: %s", name, why)
		}
	}
	for _, name := range []string{
		"Аna",                  // «А» cirílica y el resto latino
		"Jоse Pérez",           // «о» cirílica
		"Carlοs",               // ómicron griega
		"ɑdmin 🚀",              // un emoji no la esconde
		"\u0430\u0440\u0456 ✅", // ni a «api» en cirílico
		"Ивaн",                 // una «a» latina dentro del cirílico
		"\u0410\u2009na",       // un espacio fino no la separa de su palabra
		"\u237admin",           // un signo usado de letra
		"\u0430\u0440\u0456 ×", // ni un signo de adorno esconde «api»
		"ana\u200b",            // ancho cero
		"Ana\u202egarcía",      // cambia el orden
		"\u0430\u0440\u0456",   // «api» entero en cirílico
		"ɑdmin",                // alfa latina
		"𝐣𝐢𝐠𝐡𝐮𝐛",               // letras de adorno
		"ｓｕｐｐｏｒｔ",              // letras anchas
	} {
		if accounts.Imitation(name) == "" {
			t.Errorf("%q pasa", name)
		}
	}

}

// Con letras de otro alfabeto, el nombre que se lee como el de una cuenta que ya existe no vale; el propio sí.
func TestCheckVisibleName(t *testing.T) {
	ctx := context.Background()
	q := &lookalikes{taken: "coco"}
	const cyrillic = "сосо" // entero en cirílico: se lee «coco»
	if err := accounts.CheckVisibleName(ctx, q, cyrillic, "eva"); accounts.KindOf(err) != accounts.KindConflict {
		t.Errorf("imitar a otra cuenta: %v", err)
	}
	if err := accounts.CheckVisibleName(ctx, q, cyrillic, "coco"); err != nil {
		t.Errorf("repetir el propio: %v", err)
	}
	for _, name := range []string{cyrillic + " ✅", cyrillic + " 🚀", "\u0441\u043e\u200a\u0441\u043e", cyrillic + " á"} {
		if err := accounts.CheckVisibleName(ctx, q, name, "eva"); name != cyrillic+" á" && accounts.KindOf(err) != accounts.KindConflict {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"Mª José", "Ana × Luis", "¡Hola!", "أحمد", "عبد الله", "יוסי"} {
		if why := accounts.Dubious(name); why != "" {
			t.Errorf("%q señalado: %s", name, why)
		}
	}
	if accounts.Dubious(cyrillic+" 中") == "" {
		t.Errorf("%q sin señalar", cyrillic+" 中")
	}
	// Sus letras sueltas parecen latinas («ا» como «l»): no por eso es el nombre de nadie, aunque ese exista.
	for _, name := range []string{"أحمد", "عبد الله", "יוסי"} {
		if err := accounts.CheckVisibleName(ctx, allTaken{}, name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for sent, want := range map[string]string{cyrillic: "eva", "\u0410na": "eva", "Eva Ruiz": "Eva Ruiz"} {
		if got, err := accounts.ProviderName(ctx, q, sent, "eva"); err != nil || got != want {
			t.Errorf("ProviderName(%q) = %q %v", sent, got, err)
		}
	}
	for _, name := range []string{"Coco", "Çoço", "Иван", "c0c0"} { // latinos o ilegibles en ASCII: pueden repetirse
		if err := accounts.CheckVisibleName(ctx, q, name, "eva"); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
}
