package schwifty

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func TestParseBICBTRL(t *testing.T) {
	b, err := ParseBIC("BTRLRO22")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, got, want string }{
		{"Compact", b.Compact(), "BTRLRO22"},
		{"String", b.String(), "BTRLRO22"},
		{"Formatted", b.Formatted(), "BTRL RO 22"},
		{"CountryCode", b.CountryCode(), "RO"},
		{"LocationCode", b.LocationCode(), "22"},
		{"BankCode", b.BankCode(), "BTRL"},
		{"BranchCode", b.BranchCode(), ""},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	bank, ok := b.Bank()
	if !ok {
		t.Fatal("Bank() not found")
	}
	if bank.Name != "Banca Transilvania SA" || bank.CountryCode != "RO" || bank.BIC != "BTRLRO22" {
		t.Errorf("Bank() = %+v", bank)
	}
	if got := b.BankNames(); !slices.Equal(got, []string{"Banca Transilvania SA"}) {
		t.Errorf("BankNames() = %q", got)
	}
}

func TestParseBICNormalises(t *testing.T) {
	// common.clean: every \s character is removed, then the value is upper-cased.
	for _, in := range []string{"btrlro22", " BTRL RO22\n", "BTRL RO　22", "\x1cBTRLRO22"} {
		b, err := ParseBIC(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if b.Compact() != "BTRLRO22" {
			t.Errorf("%q: Compact = %q", in, b.Compact())
		}
	}
	// str.upper maps ß to SS, so the length is counted after upper-casing.
	if b, err := ParseBIC("deutdeß"); err != nil || b.Compact() != "DEUTDESS" {
		t.Errorf("deutdeß: %q %v, want DEUTDESS", b.Compact(), err)
	}
	if _, err := ParseBIC("btrlrosß"); err == nil || err.Error() != "Invalid length '9'" {
		t.Errorf("btrlrosß: %v, want Invalid length '9'", err)
	}
}

func TestParseBICBranch(t *testing.T) {
	b, err := ParseBIC("MARKDEF1100")
	if err != nil {
		t.Fatal(err)
	}
	if b.Formatted() != "MARK DE F1 100" || b.BranchCode() != "100" {
		t.Errorf("got %q / %q", b.Formatted(), b.BranchCode())
	}
	if got := b.BankNames(); !slices.Equal(got, []string{"Bundesbank"}) {
		t.Errorf("BankNames() = %q", got)
	}
	if got := b.BankShortNames(); !slices.Equal(got, []string{"BBk Berlin"}) {
		t.Errorf("BankShortNames() = %q", got)
	}
}

func TestParseBICErrors(t *testing.T) {
	for _, c := range []struct{ in, typ, msg string }{
		{"BTRLRO2", "InvalidLength", "Invalid length '7'"},
		{"", "InvalidLength", "Invalid length '0'"},
		{"DEUTDEFFXX", "InvalidLength", "Invalid length '10'"},
		{"DEUT1EFF", "InvalidStructure", "Invalid structure 'DEUT1EFF'"},
		{"deut\U0001F600eff", "InvalidStructure", "Invalid structure 'DEUT\U0001F600EFF'"},
		{"DEUTUSFX", "", ""}, // US is an ISO country: valid
		{"DEUTXXFF", "InvalidCountryCode", "Invalid country code 'XX'"},
		{"ABCDXK99", "", ""}, // Kosovo, not ISO 3166-1 but used by SWIFT
	} {
		_, err := ParseBIC(c.in)
		if c.typ == "" {
			if err != nil {
				t.Errorf("%q: unexpected error %v", c.in, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%q: no error", c.in)
			continue
		}
		if got := ErrorType(err); got != c.typ {
			t.Errorf("%q: ErrorType = %q, want %q", c.in, got, c.typ)
		}
		if err.Error() != c.msg {
			t.Errorf("%q: Error() = %q, want %q", c.in, err.Error(), c.msg)
		}
	}
	_, err := ParseBIC("BTRLRO2")
	var le *InvalidLengthError
	if !errors.As(err, &le) {
		t.Errorf("errors.As(*InvalidLengthError) failed for %T", err)
	}
	if ErrorType(errors.New("other")) != "" || ErrorType(nil) != "" {
		t.Error("ErrorType of a foreign error must be empty")
	}
}

func TestZeroBIC(t *testing.T) {
	var b BIC
	if b.Compact() != "" || b.CountryCode() != "" || b.BranchCode() != "" {
		t.Error("zero BIC has parts")
	}
	if b.Formatted() != "  " { // BIC("", allow_invalid=True).formatted
		t.Errorf("zero BIC Formatted = %q, want two spaces", b.Formatted())
	}
	if _, ok := b.Bank(); ok {
		t.Error("zero BIC has a bank")
	}
	if b.BankNames() != nil {
		t.Error("zero BIC has bank names")
	}
}

func FuzzParseBIC(f *testing.F) {
	c := loadParityF(f)
	for i, cs := range c.BIC {
		if i%37 == 0 || !cs.Ok {
			f.Add(cs.Input)
		}
	}
	f.Add("\xff\xfeDEUTDEFF")
	f.Add("ﬁﬁﬁﬁROﬁ")
	f.Fuzz(func(t *testing.T, s string) {
		b, err := ParseBIC(s)
		if err != nil {
			if ErrorType(err) == "" {
				t.Fatalf("%q: untyped error %v", s, err)
			}
			if b != (BIC{}) {
				t.Fatalf("%q: non-zero BIC with error", s)
			}
			return
		}
		cp := b.Compact()
		if n := len(cp); (n != 8 && n != 11) || !utf8.ValidString(cp) || strings.ContainsFunc(cp, func(r rune) bool { return r >= utf8.RuneSelf }) {
			t.Fatalf("%q: bad compact %q", s, cp)
		}
		if strings.ReplaceAll(b.Formatted(), " ", "") != cp {
			t.Fatalf("%q: Formatted %q", s, b.Formatted())
		}
		bank, ok := b.Bank()
		names := b.BankNames()
		if ok != (len(names) > 0) || ok && names[0] != bank.Name {
			t.Fatalf("%q: Bank %v %+v vs names %q", s, ok, bank, names)
		}
		_ = b.BankShortNames()
	})
}

func TestParseBICConcurrent(t *testing.T) {
	// The registry is loaded lazily on first use; run with -race.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, err := ParseBIC("BTRLRO22XXX")
			if err != nil {
				t.Error(err)
				return
			}
			if bank, ok := b.Bank(); !ok || bank.Name != "Banca Transilvania SA" {
				t.Errorf("Bank() = %+v, %v", bank, ok)
			}
		}()
	}
	wg.Wait()
}
