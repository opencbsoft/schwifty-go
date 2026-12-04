package schwifty

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func TestParseIBANRO(t *testing.T) {
	i, err := ParseIBAN("RO49 AAAA 1B31 0075 9384 0000")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, got, want string }{
		{"Compact", i.Compact(), "RO49AAAA1B31007593840000"},
		{"String", i.String(), "RO49AAAA1B31007593840000"},
		{"Formatted", i.Formatted(), "RO49 AAAA 1B31 0075 9384 0000"},
		{"CountryCode", i.CountryCode(), "RO"},
		{"ChecksumDigits", i.ChecksumDigits(), "49"},
		{"BBAN", i.BBAN(), "AAAA1B31007593840000"},
		{"BankCode", i.BankCode(), "AAAA"},
		{"BranchCode", i.BranchCode(), ""},
		{"AccountCode", i.AccountCode(), "1B31007593840000"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	if i.Length() != 24 {
		t.Errorf("Length = %d, want 24", i.Length())
	}
	if b, ok := i.Bank(); ok {
		t.Errorf("Bank() = %+v, want none", b)
	}
	if b, ok := i.BIC(); ok {
		t.Errorf("BIC() = %v, want none", b)
	}
}

func TestParseIBANBank(t *testing.T) {
	// Values from schwifty 2026.11.4.
	for _, c := range []struct {
		in, compact, formatted, bank, branch, account, bic, name, short string
	}{
		{"DE89 3704 0044 0532 0130 00", "DE89370400440532013000", "DE89 3704 0044 0532 0130 00",
			"37040044", "", "0532013000", "COBADEFF", "Commerzbank", "Commerzbank Köln"},
		{"FR14 2004 1010 0505 0001 3M02 606", "FR1420041010050500013M02606", "FR14 2004 1010 0505 0001 3M02 606",
			"20041", "01005", "0500013M026", "PSSTFRPP", "La Banque Postale", "La Banque Postale"},
		// ı upper-cases to I (str.upper), so this is an Italian IBAN.
		{"ıt60x0542811101000000123456", "IT60X0542811101000000123456", "IT60 X054 2811 1010 0000 0123 456",
			"05428", "11101", "000000123456", "BCITITMM", "INTESA SANPAOLO S.P.A.", "INTESA SANPAOLO S.P.A."},
		{"GB82 WEST 1234 5698 7654 32", "GB82WEST12345698765432", "GB82 WEST 1234 5698 7654 32",
			"WEST", "123456", "98765432", "", "", ""},
	} {
		i, err := ParseIBAN(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if i.Compact() != c.compact || i.Formatted() != c.formatted || i.BankCode() != c.bank ||
			i.BranchCode() != c.branch || i.AccountCode() != c.account {
			t.Errorf("%q: got %q %q %q %q %q", c.in, i.Compact(), i.Formatted(), i.BankCode(), i.BranchCode(), i.AccountCode())
		}
		bic, ok := i.BIC()
		if ok != (c.bic != "") || bic.Compact() != c.bic {
			t.Errorf("%q: BIC() = %q, %v, want %q", c.in, bic, ok, c.bic)
		}
		bank, ok := i.Bank()
		if ok != (c.name != "") || bank.Name != c.name || bank.ShortName != c.short {
			t.Errorf("%q: Bank() = %+v, %v, want %q", c.in, bank, ok, c.name)
		}
		if ok && bank.BIC != bic.Compact() {
			t.Errorf("%q: Bank().BIC %q != BIC() %q", c.in, bank.BIC, bic)
		}
	}
}

func TestParseIBANNormalises(t *testing.T) {
	// common.clean: every \s character goes (NBSP, U+001C, a trailing newline),
	// then str.upper.
	for _, in := range []string{
		"de89370400440532013000",
		"DE89 3704 0044 0532 0130 00\n",
		"DE89 3704 0044 0532 0130 00 ",
		"\tDE89\x1c370400440532013000",
		"DE89　370400440532013000",
	} {
		i, err := ParseIBAN(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if i.Compact() != "DE89370400440532013000" {
			t.Errorf("%q: Compact = %q", in, i.Compact())
		}
	}
}

func TestParseIBANErrors(t *testing.T) {
	for _, c := range []struct{ in, typ, msg string }{
		{"RO49AAAA1B31007593840001", "InvalidChecksumDigits", "Invalid checksum digits"},
		// The plan said "Invalid length '4'"; schwifty checks the characters first.
		{"XX00", "InvalidStructure", "Invalid characters in IBAN XX00"},
		{"de89370400440532013000x", "InvalidLength", "Invalid IBAN length"},
		{"", "InvalidStructure", "Invalid characters in IBAN "},
		{"\n", "InvalidStructure", "Invalid characters in IBAN "},
		{"de89", "InvalidStructure", "Invalid characters in IBAN DE89"},
		{"1E89370400440532013000", "InvalidStructure", "Invalid characters in IBAN 1E89370400440532013000"},
		{"DE89!370400440532013000", "InvalidStructure", "Invalid characters in IBAN DE89!370400440532013000"},
		{"US64SVBKUS6S3300958879", "InvalidCountryCode", "Unknown country-code 'US'"},
		{"XX89370400440532013000", "InvalidCountryCode", "Unknown country-code 'XX'"},
		{"DE583704004405320130AB", "InvalidStructure", "Invalid BBAN structure: '3704004405320130AB' doesn't match '8!n10!n'"},
		{"DE00370400440532013000", "InvalidChecksumDigits", "Invalid checksum digits"},
		{"DE01370400440532013000", "InvalidChecksumDigits", "Invalid checksum digits"},
		{"DE99370400440532013000", "InvalidChecksumDigits", "Invalid checksum digits"},
		// re's \d matches any Unicode decimal digit, so fullwidth check digits pass
		// the character check and fail the checksum; in the BBAN they do not.
		{"DE８９370400440532013000", "InvalidChecksumDigits", "Invalid checksum digits"},
		{"DE89٣70400440532013000", "InvalidStructure", "Invalid characters in IBAN DE89٣70400440532013000"},
		{"٣٣", "InvalidStructure", "Invalid characters in IBAN ٣٣"},
		// ſ upper-cases to S: a Swedish IBAN of German length.
		{"ſe89370400440532013000", "InvalidLength", "Invalid IBAN length"},
		{"DE89370400440532013000\U0001F600", "InvalidStructure", "Invalid characters in IBAN DE89370400440532013000\U0001F600"},
	} {
		i, err := ParseIBAN(c.in)
		if err == nil {
			t.Errorf("%q: no error", c.in)
			continue
		}
		if i != (IBAN{}) {
			t.Errorf("%q: non-zero IBAN with error", c.in)
		}
		if got := ErrorType(err); got != c.typ {
			t.Errorf("%q: ErrorType = %q, want %q", c.in, got, c.typ)
		}
		if err.Error() != c.msg {
			t.Errorf("%q: Error() = %q, want %q", c.in, err.Error(), c.msg)
		}
	}
	_, err := ParseIBAN("RO49AAAA1B31007593840001")
	var ce *InvalidChecksumDigitsError
	if !errors.As(err, &ce) {
		t.Errorf("errors.As(*InvalidChecksumDigitsError) failed for %T", err)
	}
	_, err = ParseIBAN("XX89370400440532013000")
	var cc *InvalidCountryCodeError
	if !errors.As(err, &cc) {
		t.Errorf("errors.As(*InvalidCountryCodeError) failed for %T", err)
	}
}

func TestZeroIBAN(t *testing.T) {
	var i IBAN
	if i.Compact() != "" || i.Formatted() != "" || i.CountryCode() != "" || i.ChecksumDigits() != "" ||
		i.Length() != 0 || i.BBAN() != "" || i.BankCode() != "" || i.BranchCode() != "" || i.AccountCode() != "" {
		t.Error("zero IBAN has parts")
	}
	if _, ok := i.Bank(); ok {
		t.Error("zero IBAN has a bank")
	}
	if _, ok := i.BIC(); ok {
		t.Error("zero IBAN has a BIC")
	}
}

func TestPySlice(t *testing.T) {
	// Base._get_slice (common.py:46-49) with Python slicing: out of range or
	// reversed ranges give "", never a panic.
	for _, c := range []struct {
		start, end int
		want       string
	}{
		{0, 0, ""}, {0, 3, "abc"}, {1, 3, "bc"}, {3, 1, ""}, {4, 4, ""}, {0, 5, ""}, {-2, 4, "cd"}, {-9, 2, "ab"}, {1, -1, "bc"},
	} {
		if got := pySlice("abcd", c.start, c.end); got != c.want {
			t.Errorf("pySlice(abcd, %d, %d) = %q, want %q", c.start, c.end, got, c.want)
		}
	}
}

func TestParseIBANConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			i, err := ParseIBAN("DE89 3704 0044 0532 0130 00")
			if err != nil {
				t.Error(err)
				return
			}
			if b, ok := i.Bank(); !ok || b.Name != "Commerzbank" {
				t.Errorf("Bank() = %+v, %v", b, ok)
			}
		}()
	}
	wg.Wait()
}

func FuzzParseIBAN(f *testing.F) {
	c := loadParityF(f)
	for i, cs := range c.IBAN {
		if i%23 == 0 || (!cs.Ok && i%3 == 0) || !utf8.ValidString(cs.Input) || strings.ContainsFunc(cs.Input, func(r rune) bool { return r >= utf8.RuneSelf }) {
			f.Add(cs.Input)
		}
	}
	f.Add("\xff\xfeDE89370400440532013000")
	f.Add("DE89370400440532013000\xc3")
	f.Add("ﬀ89370400440532013000")
	f.Fuzz(func(t *testing.T, s string) {
		i, err := ParseIBAN(s)
		if err != nil {
			if ErrorType(err) == "" {
				t.Fatalf("%q: untyped error %v", s, err)
			}
			if i != (IBAN{}) {
				t.Fatalf("%q: non-zero IBAN with error", s)
			}
			return
		}
		cp := i.Compact()
		for j := 0; j < len(cp); j++ {
			if b := cp[j]; !('A' <= b && b <= 'Z' || '0' <= b && b <= '9') {
				t.Fatalf("%q: compact %q is not upper-case ASCII alphanumeric", s, cp)
			}
		}
		if i.Length() != len(cp) || strings.ReplaceAll(i.Formatted(), " ", "") != cp ||
			i.CountryCode()+i.ChecksumDigits()+i.BBAN() != cp {
			t.Fatalf("%q: inconsistent parts of %q", s, cp)
		}
		for _, part := range []string{i.BankCode(), i.BranchCode(), i.AccountCode()} {
			if !strings.Contains(i.BBAN(), part) {
				t.Fatalf("%q: component %q not in BBAN %q", s, part, i.BBAN())
			}
		}
		if again, err := ParseIBAN(cp); err != nil || again != i {
			t.Fatalf("%q: compact %q does not parse to itself: %v", s, cp, err)
		}
		bank, bankOK := i.Bank()
		bic, bicOK := i.BIC()
		if bankOK && bank.BIC != "" && (!bicOK || bic.Compact() != bank.BIC) {
			t.Fatalf("%q: Bank().BIC %q, BIC() %q %v", s, bank.BIC, bic, bicOK)
		}
		if bicOK && !bankOK {
			t.Fatalf("%q: BIC %q without bank", s, bic)
		}
	})
}
