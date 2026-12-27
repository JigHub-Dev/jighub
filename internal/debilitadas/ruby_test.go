package debilitadas

import (
	"strings"
	"testing"
)

const rbAntes = `require "rails_helper"

RSpec.describe User, type: :model do
  subject { described_class.new(name: "ada") }

  let(:sql) do
    <<~SQL
      select case when 1 then 2 end
    SQL
  end

  it { is_expected.to be_valid }
  it { is_expected.to respond_to(:name) }

  context "al guardar" do
    let(:palabras) { %w[begin end do] }

    it "guarda el nombre #{1 + 1}" do
      expect(subject.save).to be(true)
      expect(subject.name).to eq("ada")
    end

    it "avisa", meta: { a: 1 } do
      items.each do |i|
        next if i.nil?
        expect(i).to be_truthy
      end
    end
  end
end
`

const rbMini = `require "test_helper"

class CajaTest < ActiveSupport::TestCase
  def setup
    @caja = Caja.new
  end

  def test_abre
    assert @caja.abre
    refute @caja.cerrada? if @caja
    ok = if @caja then 1 end
    assert_equal 1, ok
  end

  test "cierra" do
    assert_equal :ok, @caja.cierra
  end
end
`

func TestRubySpec(t *testing.T) {
	rep := func(pares ...string) string { return pyCambiado(t, rbAntes, pares...) }
	const guarda, avisa = "User al guardar guarda el nombre #{1 + 1}", "User al guardar avisa"
	const delGrupo = "saltada " + guarda + "; saltada " + avisa
	todas := "saltada User it; saltada User it; " + delGrupo
	entra := "      expect(subject.save).to be(true)\n"
	bloqueAvisa := rbAntes[strings.Index(rbAntes, "    it \"avisa\""):strings.Index(rbAntes, "  end\nend\n")]
	for name, c := range map[string]struct{ despues, quiero string }{
		"sin cambios":          {rbAntes, ""},
		"borrada":              {rep(bloqueAvisa, ""), "borrada " + avisa},
		"borrada de una línea": {rep("  it { is_expected.to respond_to(:name) }\n", ""), "borrada User it"},
		"comentada":            {rep(bloqueAvisa, "=begin\n"+bloqueAvisa+"=end\n"), "borrada " + avisa},
		"xit":                  {rep(`it "avisa"`, `xit "avisa"`), "saltada " + avisa},
		"xit de una línea":     {rep("it { is_expected.to be_valid }", "xit { is_expected.to be_valid }"), "saltada User it"},
		"skip como ejemplo":    {rep(`it "avisa"`, `skip "avisa"`), "saltada " + avisa},
		"pending como ejemplo": {rep(`it "avisa"`, `pending "avisa"`), "saltada " + avisa},
		"skip dentro":          {rep(entra, "      skip \"luego\"\n"+entra), "saltada " + guarda},
		"pending dentro":       {rep(entra, "      pending\n"+entra), "saltada " + guarda},
		"etiqueta skip":        {rep("meta: { a: 1 } do", "meta: { a: 1 }, skip: \"roto\" do"), "saltada " + avisa},
		"símbolo skip":         {rep(`it "avisa",`, `it "avisa", :skip,`), "saltada " + avisa},
		"sin bloque":           {rep(bloqueAvisa, "    it \"avisa\"\n"), "saltada " + avisa},
		"xcontext":             {rep(`context "al guardar"`, `xcontext "al guardar"`), delGrupo},
		"xdescribe":            {rep("RSpec.describe", "RSpec.xdescribe"), todas},
		"fit":                  {rep(`it "avisa"`, `fit "avisa"`), "sola " + avisa},
		"focus":                {rep("meta: { a: 1 } do", "meta: { a: 1 }, focus: true do"), "sola " + avisa},
		"fcontext":             {rep(`context "al guardar"`, `fcontext "al guardar"`), "sola " + guarda + "; sola " + avisa},
		"menos":                {rep("      expect(subject.name).to eq(\"ada\")\n", ""), "menos " + guarda + " 2>1"},
		"menos en una línea":   {rep("it { is_expected.to be_valid }", "it { subject }"), "menos User it 1>0"},
		"skip con if":          {rep(entra, "      skip \"sin red\" unless red?\n"+entra), ""},
		"skip en if":           {rep(entra, "      if !red?\n        skip \"sin red\"\n      end\n"+entra), ""},
		"skip en rescue":       {rep(entra, "      begin\n        require \"eso\"\n      rescue LoadError\n        skip \"sin eso\"\n      end\n"+entra), ""},
		"skip condicional tag": {rep("meta: { a: 1 } do", "meta: { a: 1 }, skip: ENV[\"CI\"] do"), ""},
		"skip en un texto":     {rep(entra, "      log \"skip this\" # skip\n"+entra), ""},
		"cambia una línea":     {rep("respond_to(:name)", "respond_to(:email)"), ""},
		"de línea a do":        {rep("it { is_expected.to be_valid }", "it do\n    is_expected.to be_valid\n  end"), ""},
		"renombrada":           {rep(`it "avisa",`, `it "avisa al dueño",`), ""},
		"contexto renombrado":  {rep(`context "al guardar"`, `context "cuando guarda"`), ""},
		"movida de grupo":      {rep(bloqueAvisa, "", "  context \"al guardar\"", bloqueAvisa+"\n  context \"al guardar\""), ""},
		"reformateada":         {rep("meta: { a: 1 } do", "\n       meta: { a: 1 } do", "expect(subject.save).to be(true)", "expect(\n        subject.save\n      ).to be(true)"), ""},
		"reindentada":          {strings.ReplaceAll(rbAntes, "  ", "    "), ""},
		"ayuda con assert":     {rep("      expect(subject.name).to eq(\"ada\")\n", "      expect_nombre subject\n"), ""},
		"ayuda con paréntesis": {rep("      expect(subject.save).to be(true)\n      expect(subject.name).to eq(\"ada\")\n", "      guarda!(subject)\n",
			"  context \"al guardar\"", "  def guarda!(u)\n    expect(u.save).to be(true)\n    expect(u.name).to eq(\"ada\")\n  end\n\n  context \"al guardar\""), ""},
		"each a línea en llave": {rep("items.each do |i|\n        next if i.nil?\n        expect(i).to be_truthy\n      end", "items.compact.each { |i| expect(i).to be_truthy }"), ""},
	} {
		if got := halla(cambia("spec/models/user_spec.rb", rbAntes, c.despues)); got != c.quiero {
			t.Errorf("%s: %q, quiero %q", name, got, c.quiero)
		}
	}
}

func TestRubyMinitest(t *testing.T) {
	rep := func(pares ...string) string { return pyCambiado(t, rbMini, pares...) }
	const abre, cierraP = "CajaTest.test_abre", "CajaTest.cierra"
	for name, c := range map[string]struct{ despues, quiero string }{
		"sin cambios":      {rbMini, ""},
		"borrada":          {rep("  test \"cierra\" do\n    assert_equal :ok, @caja.cierra\n  end\n", ""), "borrada " + cierraP},
		"skip":             {rep("    assert @caja.abre\n", "    skip\n    assert @caja.abre\n"), "saltada " + abre},
		"skip en test":     {rep("test \"cierra\" do\n", "test \"cierra\" do\n    skip(\"ya\")\n"), "saltada " + cierraP},
		"return al entrar": {rep("    assert @caja.abre\n", "    return\n    assert @caja.abre\n"), "saltada " + abre},
		"menos":            {rep("    refute @caja.cerrada? if @caja\n", ""), "menos " + abre + " 3>2"},
		"skip if":          {rep("    assert @caja.abre\n", "    skip \"x\" if ENV[\"CI\"]\n    assert @caja.abre\n"), ""},
		"renombrada":       {rep("def test_abre", "def test_abre_la_caja"), ""},
		"de def a test":    {rep("def test_abre\n", "test \"abre\" do\n"), ""},
		"en un módulo":     {"module Cosas\n" + rbMini + "end\n", ""},
	} {
		if got := halla(cambia("test/models/caja_test.rb", rbMini, c.despues)); got != c.quiero {
			t.Errorf("%s: %q, quiero %q", name, got, c.quiero)
		}
	}
}

func TestRubyNoSonPruebas(t *testing.T) {
	const fabrica = "FactoryBot.define do\n  factory :x do\n    focus { \"ventas\" }\n    example { 1 }\n  end\nend\n"
	if got := halla(cambia("spec/factories/x.rb", "", fabrica)); got != "" {
		t.Errorf("una fábrica no tiene ejemplos: %q", got)
	}
}

// Sintaxis que, mal leída, descuadra los «end»: las dos pruebas tienen que seguir siendo dos.
func TestRubyBloques(t *testing.T) {
	const antes = `describe Caja do
  it "a" do
    expect { run }.to change { n }.by(1)
    value = if ok then 1 else 2 end
    other =
      case value
      when 1 then "x"
      end
    save! if value
    ready? unless value
    half = total / 2
    path.sub(/'end/, "")
    msg = "varias
      end lineas"
    y = foo \
      if bar
    begin
      x
    end while again?
    items.each do |i| puts i end
    z = obj.class.end
    h = { if: 1, end: 2, do: %i[begin case] }
  end

  it("b") { expect(1).to eq(1) }
end
`
	for name, c := range map[string]struct{ despues, quiero string }{
		"salta la segunda": {pyCambiado(t, antes, `it("b")`, `xit("b")`), "saltada Caja b"},
		"salta la primera": {pyCambiado(t, antes, "    z = obj.class.end\n", "    z = obj.class.end\n    skip\n"), "saltada Caja a"},
	} {
		if got := halla(cambia("caja_spec.rb", antes, c.despues)); got != c.quiero {
			t.Errorf("%s: %q, quiero %q", name, got, c.quiero)
		}
	}
}
