package symbols

import (
	"strings"
	"testing"
	"time"
)

func TestCSharp(t *testing.T) {
	check(t, CSharp, `using System;
// class Comentada {}
namespace Acme.Lib;

[Serializable]
public sealed partial class Cuenta : Base, IDisposable
{
    public const int Max = 10;
    public static readonly string Nombre = "class Falsa {";
    private readonly List<int> _items = new();
    public event EventHandler Cambiada;

    public Cuenta(int a) : base(a) { }

    public int Total { get; private set; }
    public string Titulo => Nombre;
    public decimal Saldo
    {
        get { return Calcular(); }
    }

    [Obsolete("x")] public async Task<List<int>> Leer<T>(string ruta) where T : class
    {
        var s = @"C:\tmp\"" { void NoSoy() {";
        if (s.Length > 0) { Leer<T>(s); }
        return null;
    }

    void IDisposable.Dispose() { }

    public delegate void Aviso(int x);

    public record struct Punto(int X, int Y);
}

public interface IRepo<T>
{
    T Buscar(int id);
}

internal enum Color { Rojo, Verde }
`,
		"module Acme.Lib@3", "class Cuenta@6", "const Max@8 in Cuenta", "const Nombre@9 in Cuenta", "var Cambiada@11 in Cuenta",
		"method Cuenta@13 in Cuenta", "var Total@15 in Cuenta", "var Titulo@16 in Cuenta", "var Saldo@17 in Cuenta",
		"method Leer@22 in Cuenta", "method Dispose@29 in Cuenta", "type Aviso@31 in Cuenta", "struct Punto@33 in Cuenta",
		"interface IRepo@36", "method Buscar@38 in IRepo", "enum Color@41")
}

func TestCSharpBlockNamespace(t *testing.T) {
	check(t, CSharp, "namespace Acme\n{\n    public static class Util\n    {\n        public static int Doble(int x) => x * 2;\n    }\n}\n",
		"module Acme@1", "class Util@3 in Acme", "method Doble@5 in Acme.Util")
}

// Entradas hostiles: cadenas sin cerrar, miles de clases anidadas y líneas enormes terminan pronto.
func TestCSharpHostil(t *testing.T) {
	start := time.Now()
	for _, src := range []string{
		"var x = @\"" + strings.Repeat("\"\"", 200_000),
		"var x = $@\"" + strings.Repeat("{", 500_000),
		strings.Repeat("public class Abcdefghij {\n", 20_000),
		"[" + strings.Repeat("a", 900_000),
		"public " + strings.Repeat("a ", 100_000) + "(",
		strings.Repeat("static ", 100_000),
	} {
		Extract(CSharp, []byte(src))
		Idents(CSharp, []byte(src))
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Fatalf("tardó %s", d)
	}
}
