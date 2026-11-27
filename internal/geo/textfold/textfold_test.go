package textfold

import "testing"

func TestFold(t *testing.T) {
	cases := []struct{ text, want string }{
		{"", ""},
		{"   ", ""},
		{"Banco do Brasil", "banco do brasil"},
		{"BANCO DO BRASIL S.A.", "banco do brasil s a"},
		{"Banco do Brasil S/A", "banco do brasil s a"},
		{"Itaú", "itau"},
		{"ITAÚ UNIBANCO", "itau unibanco"},
		{"São João - Centro", "sao joao centro"},
		{"AÇÃO, Coração & Pão", "acao coracao pao"},
		{"  Bradesco  -  Dia&Noite ", "bradesco dia noite"},
		{"Banco24Horas", "banco24horas"},
		{"Linha 042 (Circular)", "linha 042 circular"},
		{"Avenida Conselheiro Aguiar, nº 1.234", "avenida conselheiro aguiar no 1 234"},
		{"1ª Travessa", "1a travessa"},
		{"São João", "sao joao"}, // accents as separate combining characters
		{"Straße Łódź Ærø", "strasse lodz aero"},
		{"Ônibus/Metrô", "onibus metro"},
		{"東京 Station", "東京 station"},
		{"ΑΘΗΝΑ", "αθηνα"},
		{"\xff\xfeBanco", "banco"}, // bytes that are not valid UTF-8 separate words
		{"...", ""},
	}
	for _, test := range cases {
		if got := Fold(test.text); got != test.want {
			t.Errorf("Fold(%q) = %q, want %q", test.text, got, test.want)
		}
	}

	// Folding what is already folded changes nothing.
	for _, test := range cases {
		if again := Fold(test.want); again != test.want {
			t.Errorf("Fold(%q) = %q: folding twice differs from folding once", test.want, again)
		}
	}
}

func TestContains(t *testing.T) {
	cases := []struct {
		text, folded string
		want         bool
	}{
		{"Banco do Brasil S.A.", "banco do brasil", true},
		{"BANCO DO BRASIL", "banco do brasil", true},
		{"Itaú Unibanco", "itau", true},
		{"Bradesco", "banco do brasil", false},
		{"Banco do Nordeste do Brasil", "banco do brasil", false},
		{"anything", "", true},
		{"", "itau", false},
	}
	for _, test := range cases {
		if got := Contains(test.text, test.folded); got != test.want {
			t.Errorf("Contains(%q, %q) = %v, want %v", test.text, test.folded, got, test.want)
		}
	}
}

func BenchmarkFoldASCII(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		Fold("Banco do Brasil S.A. - Agencia Boa Viagem")
	}
}

func BenchmarkFoldAccented(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		Fold("São João da Boa Vista - Estação Rodoviária")
	}
}
