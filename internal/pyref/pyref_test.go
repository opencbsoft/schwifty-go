package pyref

import "testing"

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"":               "",
		" de89 \t3704\n": "DE893704",
		"a b　c\x1cd":     "ABCD",
		"straße":         "STRASSE",
		"ﬁ":              "FI",
		"ŉ":              "ʼN",
		"é\U0001F600":    "É\U0001F600",
		"\xffa":          "�A",
		"\U00010D82":     "\U00010D82", // Garay: Unicode 16, unknown to Python 3.13
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsAlpha2(t *testing.T) {
	if !IsAlpha2("RO") || !IsAlpha2("US") || IsAlpha2("XK") || IsAlpha2("ro") || IsAlpha2("XX") {
		t.Error("IsAlpha2")
	}
	if len(alpha2) != 249 {
		t.Errorf("%d country codes", len(alpha2))
	}
}

func TestIsDigit(t *testing.T) {
	for _, r := range []rune{'0', '9', '٣', '۹', '０', '９', 0x1D7CE, 0x1D7FF, 0x1E950} {
		if !IsDigit(r) {
			t.Errorf("IsDigit(%U) = false", r)
		}
	}
	for _, r := range []rune{'/', ':', 'A', '²', '½', 'Ⅻ', 0x0, -1, 0xFFFD, 0x10FFFF, 0x110000} {
		if IsDigit(r) {
			t.Errorf("IsDigit(%U) = true", r)
		}
	}
	n := 0
	for i, rg := range digitRanges {
		if rg[0] > rg[1] || i > 0 && rg[0] <= digitRanges[i-1][1] {
			t.Fatalf("range %d %U..%U out of order", i, rg[0], rg[1])
		}
		n += int(rg[1]-rg[0]) + 1
	}
	if n != 680 {
		t.Errorf("%d digits, want 680 (Python 3.13, Unicode 15.1)", n)
	}
}
