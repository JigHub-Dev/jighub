package debilitadas

import (
	"strings"
	"testing"
)

const jsAntes = `import { render } from '@testing-library/react'
import { suma, resta } from '../src/math'

describe('suma', () => {
  it('works', () => {
    const r = suma(2, 2)
    expect(r).toBe(4)
    expect(suma(0, 0)).toBe(0) // } no es código
  })

  it.each([
    [1, 2, 3],
    [2, 2, 4],
    [5, 0, 5],
  ])('suma %i y %i', (a, b, w) => {
    expect(suma(a, b)).toBe(w)
  })
})

describe('resta', () => {
  it('works', async () => {
    const r = await resta(3, 1)
    assert.strictEqual(r, 2, 'con { llave')
    assert(r > 0)
  })

  for (const n of [1, 2, 3]) {
    it(` + "`quita ${n} de ${n}`" + `, () => {
      expect(resta(n, n)).toBe(0)
    })
  }
})
`

func jsCambia(antes, despues string) string { return halla(cambia("math.test.tsx", antes, despues)) }

func jsRep(t *testing.T, s string, pares ...string) string {
	t.Helper()
	for i := 0; i < len(pares); i += 2 {
		if !strings.Contains(s, pares[i]) {
			t.Fatalf("el caso no encuentra %q", pares[i])
		}
		s = strings.Replace(s, pares[i], pares[i+1], 1)
	}
	return s
}

type jsCaso struct {
	nombre string
	pares  []string // qué se reemplaza en la base
	quiero string
}

func jsProbar(t *testing.T, base string, casos []jsCaso) {
	t.Helper()
	for _, c := range casos {
		if got := jsCambia(base, jsRep(t, base, c.pares...)); got != c.quiero {
			t.Errorf("%s: %q, quiero %q", c.nombre, got, c.quiero)
		}
	}
}

func TestJSRutas(t *testing.T) {
	for _, p := range []string{"a.test.js", "a.spec.tsx", "x/a.test.mjs", "a.test.cjs", "a.spec.mts", "a.spec.cts", "a.cy.ts",
		"src/__tests__/a.jsx", "test/a.ts", "tests/x/y.js", "e2e/login.ts"} {
		if l := lenguajeDe(p); l == nil || l.nombre != "js" {
			t.Errorf("%s no se mira", p)
		}
	}
	for _, p := range []string{"src/a.ts", "latest/a.js", "a.test.json", "node_modules/x/a.test.js", "contest.js", "test.md"} {
		if l := lenguajeDe(p); l != nil {
			t.Errorf("%s se mira como %s", p, l.nombre)
		}
	}
}

func TestJSLee(t *testing.T) {
	ps, _ := leer(lenguajeDe("a.test.js"), "a.test.js", []byte(jsAntes))
	var got []string
	for _, p := range ps {
		got = append(got, p.nombre)
		if p.saltada || p.sola || len(p.comprobaciones) == 0 {
			t.Errorf("%s: %+v", p.nombre, p)
		}
	}
	want := "suma > works|suma > suma %i y %i|resta > works|resta > quita ${n} de ${n}"
	if strings.Join(got, "|") != want {
		t.Fatalf("pruebas: %q", got)
	}
	for i, n := range []int{0, 3, 0, 3} {
		if ps[i].casos != n {
			t.Errorf("%s: %d casos, quiero %d", ps[i].nombre, ps[i].casos, n)
		}
	}
}

func TestJSDebilitadas(t *testing.T) {
	works := jsAntes[strings.Index(jsAntes, "  it('works', () => {"):strings.Index(jsAntes, "  it.each")]
	jsProbar(t, jsAntes, []jsCaso{
		{"borrada", []string{works, ""}, "borrada suma > works"},
		{"comentada", []string{works, "/*" + strings.Replace(works, "// } no es código", "", 1) + "*/\n"}, "borrada suma > works"},
		{"menos", []string{"    assert(r > 0)\n", ""}, "menos resta > works 2>1"},
		{"menos en la tabla", []string{"expect(suma(a, b)).toBe(w)", "suma(a, b)"}, "menos suma > suma %i y %i 1>0"},
		{"menos filas", []string{"    [5, 0, 5],\n", ""}, "casos suma > suma %i y %i 3>2"},
		{"más filas", []string{"    [5, 0, 5],\n", "    [5, 0, 5],\n    [1, 1, 2],\n"}, ""},
		{"menos en el for", []string{"[1, 2, 3]) {", "[1, 2]) {"}, "casos resta > quita ${n} de ${n} 3>2"},
		{"tabla a una constante", []string{"for (const n of [1, 2, 3])", "const ns = [1, 2, 3] as const\n  for (const n of ns)"}, ""},
		{"forEach", []string{"  for (const n of [1, 2, 3]) {", "  ;[1, 2].forEach((n) => {", "    })\n  }\n", "    })\n  })\n"},
			"casos resta > quita ${n} de ${n} 3>2"},
		{"tabla repartida", []string{"  it.each([\n", "  const base = [[1, 2, 3], [2, 2, 4]]\n  it.each([\n    ...base,\n",
			"    [1, 2, 3],\n    [2, 2, 4],\n    [5", "    [5"}, ""},

		{"it.skip", []string{"it('works', () => {", "it.skip('works', () => {"}, "saltada suma > works"},
		{"xit", []string{"it('works', () => {", "xit('works', () => {"}, "saltada suma > works"},
		{"test.todo sin cuerpo", []string{works, "  test.todo('works')\n\n"}, "saltada suma > works"},
		{"sin función", []string{works, "  it('works')\n\n"}, "saltada suma > works"},
		{"test.fixme", []string{"it('works', () => {", "test.fixme('works', () => {"}, "saltada suma > works"},
		{"this.skip", []string{"const r = suma(2, 2)", "this.skip()\n    const r = suma(2, 2)"}, "saltada suma > works"},
		{"test.skip() dentro", []string{"const r = suma(2, 2)", "test.skip()\n    const r = suma(2, 2)"}, "saltada suma > works"},
		{"test.skip(true)", []string{"const r = suma(2, 2)", "test.skip(true, 'luego')\n    const r = suma(2, 2)"}, "saltada suma > works"},
		{"t.skip", []string{"const r = suma(2, 2)", "t.skip('luego')\n    const r = suma(2, 2)"}, "saltada suma > works"},
		{"skip del contexto", []string{"it('works', () => {", "it('works', ({ skip }) => {\n    skip()"}, "saltada suma > works"},
		{"opción skip", []string{"it('works', () => {", "it('works', { skip: true }, () => {"}, "saltada suma > works"},
		{"return al entrar", []string{"const r = suma(2, 2)", "return;\n    const r = suma(2, 2)"}, "saltada suma > works"},
		{"describe.skip", []string{"describe('resta'", "describe.skip('resta'"}, "saltada resta > works; saltada resta > quita ${n} de ${n}"},
		{"xdescribe", []string{"describe('resta'", "xdescribe('resta'"}, "saltada resta > works; saltada resta > quita ${n} de ${n}"},
		{"skip del grupo", []string{"describe('resta', () => {\n", "describe('resta', () => {\n  test.skip()\n"},
			"saltada resta > works; saltada resta > quita ${n} de ${n}"},

		{"this.skip en un if", []string{"const r = suma(2, 2)", "if (process.env.CI) this.skip()\n    const r = suma(2, 2)"}, ""},
		{"if partido en líneas", []string{"const r = suma(2, 2)", "if (\n      process.env.CI &&\n      win\n    ) {\n      this.skip()\n    }\n    const r = suma(2, 2)"}, ""},
		{"con &&", []string{"const r = suma(2, 2)", "win && this.skip()\n    const r = suma(2, 2)"}, ""},
		{"test.skip con condición", []string{"const r = suma(2, 2)", "test.skip(browserName === 'webkit', 'sin soporte')\n    const r = suma(2, 2)"}, ""},
		{"test.skip con función", []string{"describe('suma', () => {\n", "describe('suma', () => {\n  test.skip(({ browserName }) => browserName !== 'chromium', 'solo ahí')\n"}, ""},
		{"skipIf", []string{"it('works', () => {", "it.skipIf(process.platform === 'win32')('works', () => {"}, ""},
		{"runIf en el grupo", []string{"describe('resta', ", "describe.runIf(process.env.DB)('resta', "}, ""},
		{"elegido", []string{"it('works', () => {", "(win ? it.skip : it)('works', () => {"}, ""},
		{"alias", []string{"describe('suma'", "const siHay = process.env.DB ? describe : describe.skip\nsiHay('suma'"}, ""},
		{"opción con condición", []string{"it('works', () => {", "it('works', { skip: !process.env.DB }, () => {"}, ""},

		{"only", []string{"it('works', () => {", "it.only('works', () => {"}, "sola suma > works"},
		{"fit", []string{"it('works', () => {", "fit('works', () => {"}, "sola suma > works"},
		{"fdescribe", []string{"describe('resta'", "fdescribe('resta'"}, "sola resta > works; sola resta > quita ${n} de ${n}"},
		{"only nueva", []string{"describe('resta', () => {\n", "describe('resta', () => {\n  test.only('otra', () => {\n    expect(1).toBe(1)\n  })\n"},
			"sola resta > otra"},

		{"renombrada", []string{"it('works', () => {", "it('suma dos y dos', () => {"}, ""},
		{"grupo renombrado", []string{"describe('resta'", "describe('la resta'"}, ""},
		{"envuelta", []string{"describe('suma', () => {", "describe('mat', () => {\n describe('suma', () => {", "\ndescribe('resta'", "})\n\ndescribe('resta'"}, ""},
		{"a una función", []string{"expect(r).toBe(4)\n    expect(suma(0, 0)).toBe(0) // } no es código", "compara(r)",
			"describe('suma'", "function compara(r: number): void {\n  expect(r).toBe(4)\n  expect(suma(0, 0)).toBe(0)\n}\n\ndescribe('suma'"}, ""},
		{"a una flecha", []string{"expect(r).toBe(4)\n    expect(suma(0, 0)).toBe(0) // } no es código", "compara(r)",
			"describe('suma'", "const compara = async <T,>(r: T): Promise<void> => {\n  expect(r).toBe(4)\n  expect(suma(0, 0)).toBe(0)\n}\n\ndescribe('suma'"}, ""},
	})
}

// Cada ayuda se cuenta donde se usa: quitar la llamada es quitar comprobaciones.
func TestJSAyudas(t *testing.T) {
	base := `const ok = (r) => expect(r.status).toBe(200)
function cuerpo(r) {
  expect(r.body).toEqual({})
}
test('pide', async () => {
  const r = await pide()
  ok(r)
  cuerpo(r)
})
test('local', () => {
  const si = (x) => expect(x).toBe(true)
  si(a)
  si(b)
})
`
	jsProbar(t, base, []jsCaso{
		{"sin la llamada", []string{"  cuerpo(r)\n", ""}, "menos pide 2>1"},
		{"ayuda local afuera", []string{"  const si = (x) => expect(x).toBe(true)\n", "", "test('local'", "const si = (x) => expect(x).toBe(true)\ntest('local'"}, ""},
	})
}

func TestJSFormato(t *testing.T) {
	antes := `describe("api", () => {
  test("responde", async ({ page }) => {
    await expect(page.getByRole("button", { name: "Entrar" })).toBeVisible();
    cy.get("#a").should("be.visible");
    t.is(total, 3);
  });
  it('it\'s corto', () => expect(f()).toBe(1));
});
`
	despues := `describe('api', () => {
    test('responde', async ({
        page,
    }) => {
        await expect(
            page.getByRole('button', { name: 'Entrar' }),
        ).toBeVisible()
        cy.get('#a')
            .should('be.visible')
        t.is(total, 3)
    })
    it("it's corto", () => {
        expect(f()).toBe(1)
    })
})
`
	if got := jsCambia(antes, despues); got != "" {
		t.Errorf("solo formato: %s", got)
	}
	for _, c := range []string{"t.is(total, 3)\n", ".should('be.visible')\n"} {
		if got := jsCambia(antes, jsRep(t, despues, c, "\n")); got != "menos api > responde 3>2" {
			t.Errorf("sin %q: %q", c, got)
		}
	}
}

func TestJSTrampas(t *testing.T) {
	antes := `type Fila = { a: Array<string> }
const re = (s: string) => /["'{(` + "`" + `]/.test(s)
describe(Lista.name, () => {
  it('pinta', () => {
    const { container } = render(<ul>{hay && <Item {...p} />}</ul>)
    render(<p>Don't stop</p>)
    render(<a>http://x.dev</a>)
    expect(container.innerHTML).toMatch(/<\/li>\)/)
    expect(` + "`a ${b(`}`)} )`" + `).toBe(c as Fila)
  })
  test<Fila>('segunda', () => {
    expectTypeOf<Fila>(x).toEqualTypeOf<{ a: string[] }>()
  })
  it.each<[number, string]>([[1, 'a'], [2, 'b']])('fila %s', (n) => {
    expect(n).toBeTruthy()
  })
  test.each` + "`" + `
    a    | b
    ${1} | ${2}
    ${3} | ${4}
  ` + "`" + `('$a y $b', ({ a, b }) => {
    expect(a).toBeLessThan(b)
  })
  if (/x/.test(y)) it.next()
})
`
	ps, _ := leer(lenguajeDe("a.test.tsx"), "a.test.tsx", []byte(antes))
	var got []string
	for _, p := range ps {
		got = append(got, p.nombre)
		if p.saltada {
			t.Errorf("%s sale saltada", p.nombre)
		}
	}
	if want := "Lista.name > pinta|Lista.name > segunda|Lista.name > fila %s|Lista.name > $a y $b"; strings.Join(got, "|") != want {
		t.Fatalf("pruebas: %q", got)
	}
	jsProbar(t, antes, []jsCaso{
		{"menos tras el JSX", []string{"    expect(container.innerHTML).toMatch(/<\\/li>\\)/)\n", ""}, "menos Lista.name > pinta 2>1"},
		{"fila de plantilla", []string{"    ${3} | ${4}\n", ""}, "casos Lista.name > $a y $b 2>1"},
		{"fila con genéricos", []string{", [2, 'b']", ""}, "casos Lista.name > fila %s 2>1"},
	})
}

func TestJSOtrosEntornos(t *testing.T) {
	base := `import { test, expect } from '@playwright/test'
test.describe.configure({ mode: 'serial' })
test.describe('entrar', () => {
  test.beforeEach(async ({ page }) => {
    await page.goto('/')
  })
  test('con clave', async ({ page }) => {
    await test.step('envía', async () => {
      await expect(page).toHaveURL('/dentro')
    })
  })
})
context('salir', function () {
  specify('borra la sesión', function (done) {
    sesion.should.be.null
    done()
  })
})
`
	jsProbar(t, base, []jsCaso{
		{"describe.skip", []string{"test.describe(", "test.describe.skip("}, "saltada entrar > con clave"},
		{"describe.only", []string{"test.describe(", "test.describe.only("}, "sola entrar > con clave"},
		{"fixme en un hook", []string{"await page.goto('/')", "test.fixme()\n    await page.goto('/')"}, "saltada entrar > con clave"},
		{"hook con condición", []string{"await page.goto('/')", "if (!process.env.URL) test.skip()\n    await page.goto('/')"}, ""},
		{"dentro del paso", []string{"      await expect(page).toHaveURL('/dentro')\n", ""}, "menos entrar > con clave 1>0"},
		{"mocha this.skip", []string{"    sesion.should", "    this.skip()\n    sesion.should"}, "saltada salir > borra la sesión"},
		{"grupo pendiente", []string{"  specify(", "  context.skip('luego')\n  specify("}, ""},
		{"should", []string{"    sesion.should.be.null\n", ""}, "menos salir > borra la sesión 1>0"},
	})
}

func TestJSMovidaYBorrada(t *testing.T) {
	resta := jsAntes[strings.Index(jsAntes, "describe('resta'"):]
	sin := strings.Replace(jsAntes, resta, "", 1)
	if got := halla(cambia("math.test.ts", jsAntes, sin), cambia("tests/resta.ts", "", resta)); got != "" {
		t.Errorf("movida a otro archivo: %s", got)
	}
	ren := Archivo{Path: "__tests__/math.ts", OldPath: "math.test.ts", Old: []byte(jsAntes), New: []byte(jsAntes)}
	if got := halla(ren); got != "" {
		t.Errorf("archivo renombrado: %s", got)
	}
	if got := halla(cambia("math.test.ts", jsAntes, ""), cambia("math.ts", "export {}\n", "")); got != "" {
		t.Errorf("borrar el código con sus pruebas: %q", got)
	}
}
