package registry

import (
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

var (
	loadOnce sync.Once
	loaded   *Registry
	loadErr  error
)

// embedded loads the registry from the repository's data directory, which is
// byte-identical to the data embedded by the root package.
func embedded(t testing.TB) *Registry {
	t.Helper()
	loadOnce.Do(func() { loaded, loadErr = Load(os.DirFS("../../data")) })
	if loadErr != nil {
		t.Fatalf("Load: %v", loadErr)
	}
	return loaded
}

func TestSpec(t *testing.T) {
	r := embedded(t)

	de, ok := r.Spec("DE")
	if !ok {
		t.Fatal("Spec(DE) not found")
	}
	// schwifty 2026.11.4: get_iban_spec("DE").bban_spec == "8!n10!n".
	if de.Length != 22 || de.BBANSpec != "8!n10!n" || de.BBANLength != 18 {
		t.Errorf("DE = %+v", de)
	}
	if got := de.BBANRegex.String(); got != `^\d{8}\d{10}$` {
		t.Errorf("DE regex = %s", got)
	}

	ro, ok := r.Spec("RO")
	if !ok || ro.Length != 24 || ro.BBANSpec != "4!a16!c" || !ro.InSEPAZone {
		t.Errorf("RO = %+v, %v", ro, ok)
	}
	if got := ro.Positions[BankCode]; got != [2]int{0, 4} {
		t.Errorf("RO bank_code = %v", got)
	}

	for _, cc := range []string{"XX", "ro", "", "DEU"} {
		if _, ok := r.Spec(cc); ok {
			t.Errorf("Spec(%q) found, want case-sensitive miss", cc)
		}
	}
}

// Values cross-checked with schwifty 2026.11.4 (registry.get_iban_spec).
func TestSpecPositions(t *testing.T) {
	r := embedded(t)
	cases := []struct {
		country string
		want    map[string][2]int
	}{
		{"GB", map[string][2]int{BankCode: {0, 4}, BranchCode: {4, 10}, AccountCode: {10, 18}, NationalChecksumDigits: {0, 0}}},
		{"IT", map[string][2]int{BankCode: {1, 6}, BranchCode: {6, 11}, AccountCode: {11, 23}, NationalChecksumDigits: {0, 1}}},
		{"FR", map[string][2]int{BankCode: {0, 5}, BranchCode: {5, 10}, AccountCode: {10, 21}, NationalChecksumDigits: {21, 23}}},
		{"DE", map[string][2]int{BankCode: {0, 8}, BranchCode: {0, 0}, AccountCode: {8, 18}}},
		// AL: bank_code from generated.json, branch_code overwritten by overwrite.json.
		{"AL", map[string][2]int{BankCode: {0, 3}, BranchCode: {3, 7}, AccountCode: {8, 24}, NationalChecksumDigits: {7, 8}}},
		{"MU", map[string][2]int{BankCode: {0, 6}, BranchCode: {6, 8}, AccountCode: {8, 20}, CurrencyCode: {23, 26}}},
	}
	for _, c := range cases {
		s, ok := r.Spec(c.country)
		if !ok {
			t.Fatalf("Spec(%s) not found", c.country)
		}
		if len(s.Positions) != len(Components) {
			t.Errorf("%s: %d positions, want one per component (%d)", c.country, len(s.Positions), len(Components))
		}
		for comp, want := range c.want {
			if got := s.Positions[comp]; got != want {
				t.Errorf("%s %s = %v, want %v", c.country, comp, got, want)
			}
		}
	}

	it, _ := r.Spec("IT")
	if it.BBANRegex.String() != `^[A-Z]{1}\d{5}\d{5}[A-Za-z0-9]{12}$` {
		t.Errorf("IT regex = %s", it.BBANRegex)
	}
	si, _ := r.Spec("SI")
	if !reflect.DeepEqual(si.BICLookupComponents, []string{BankCode, BranchCode}) {
		t.Errorf("SI bic lookup = %v", si.BICLookupComponents)
	}
	de, _ := r.Spec("DE")
	if !reflect.DeepEqual(de.BICLookupComponents, []string{BankCode}) || len(de.Defaults) != 0 {
		t.Errorf("DE lookup/defaults = %v %v", de.BICLookupComponents, de.Defaults)
	}
	mu, _ := r.Spec("MU")
	if mu.Defaults["default_currency_code"] != "MUR" || mu.InSEPAZone {
		t.Errorf("MU = %+v", mu)
	}
	// AO only exists in overwrite.json.
	ao, ok := r.Spec("AO")
	if !ok || !ao.Aspirational || ao.Length != 25 || ao.BBANSpec != "21!n" {
		t.Errorf("AO = %+v, %v", ao, ok)
	}
}

func TestBanksByCode(t *testing.T) {
	r := embedded(t)
	banks := r.BanksByCode("RO", "BTRL")
	if len(banks) == 0 || banks[0].Name != "Banca Transilvania SA" {
		t.Fatalf("RO/BTRL = %+v", banks)
	}
	if b := banks[0]; b.BIC != "BTRLRO22" || !b.Primary || b.Status != StatusActive || b.CountryCode != "RO" {
		t.Errorf("RO/BTRL[0] = %+v", b)
	}
	if got := r.BanksByCode("ro", "BTRL"); len(got) != 0 {
		t.Errorf("lowercase country found %d banks, schwifty finds none", len(got))
	}
	if got := r.BanksByCode("RO", "btrl"); len(got) != 0 {
		t.Errorf("lowercase bank code found %d banks", len(got))
	}

	// A bank code shared by several records, in registry order (schwifty 2026.11.4:
	// 15 records, the first DEUTDEHH200; the primary office DEUTDEHH among them).
	de := r.BanksByCode("DE", "20070000")
	if len(de) != 15 || de[0].BIC != "DEUTDEHH200" {
		t.Fatalf("DE/20070000 = %d banks, first %+v", len(de), de[0])
	}
	var primaries []string
	for _, b := range de {
		if b.Primary {
			primaries = append(primaries, b.BIC)
		}
	}
	if !reflect.DeepEqual(primaries, []string{"DEUTDEHH"}) {
		t.Errorf("DE/20070000 primaries = %v", primaries)
	}

	// FR 30004: 22 records, the first the primary BNPAFRPP (stored as BNPAFRPPXXX or
	// BNPAFRPP, canonicalised).
	fr := r.BanksByCode("FR", "30004")
	if len(fr) != 22 || fr[0].BIC != "BNPAFRPP" || !fr[0].Primary || fr[1].BIC != "BNPAFRPPIFN" {
		t.Errorf("FR/30004 = %d banks, first %+v", len(fr), fr[:2])
	}

	// The result is a copy: changing it does not change the registry.
	fr[0].Name = "changed"
	if r.BanksByCode("FR", "30004")[0].Name == "changed" {
		t.Error("BanksByCode returned the registry's own slice")
	}
}

func TestBanksByBIC(t *testing.T) {
	r := embedded(t)
	for _, bic := range []string{"BTRLRO22", "BTRLRO22XXX", "btrlro22xxx", "btrlro22"} {
		banks := r.BanksByBIC(bic)
		if len(banks) != 1 || banks[0].BankCode != "BTRL" {
			t.Errorf("BanksByBIC(%q) = %+v", bic, banks)
		}
	}
	if banks := r.BanksByBIC("MARKDEF1100"); len(banks) != 1 || banks[0].BankCode != "10000000" {
		t.Errorf("MARKDEF1100 = %+v", banks)
	}
	for _, bic := range []string{"", "BT", "BTRLXX22", "BTRLRO2", "BTRLRO22ABC", "ĂĂĂĂRO22"} {
		if banks := r.BanksByBIC(bic); len(banks) != 0 {
			t.Errorf("BanksByBIC(%q) = %+v, want none", bic, banks)
		}
	}
}

func TestBankCounts(t *testing.T) {
	r := embedded(t)
	// schwifty 2026.11.4: len(get_banks_by_country(cc)).
	for cc, want := range map[string]int{"DE": 4922, "DK": 6947, "UA": 5002, "RO": 101, "AT": 890, "GB": 2754} {
		if got := len(r.BanksByCountry(cc)); got != want {
			t.Errorf("%s: %d banks, want %d", cc, got, want)
		}
	}
	total := 0
	for _, cc := range r.Countries() {
		total += len(r.BanksByCountry(cc))
	}
	if n := len(r.Countries()); n != 47 || total != 34141 {
		t.Errorf("%d countries, %d banks; want 47, 34141", n, total)
	}
}

func TestConvertSpec(t *testing.T) {
	cases := map[string]string{
		"4!a16!c":    `^[A-Z]{4}[A-Za-z0-9]{16}$`,
		"3n":         `^\d{1,3}$`,
		"8!n10!n":    `^\d{8}\d{10}$`,
		"2!e":        `^ {2}$`,
		"":           `^$`,
		"4!a2!n3!x5": `^[A-Z]{4}\d{2}3!x5$`,
	}
	for spec, want := range cases {
		if got := ConvertBBANSpecToRegex(spec); got != want {
			t.Errorf("ConvertBBANSpecToRegex(%q) = %s, want %s", spec, got, want)
		}
	}
}

func TestMergeDicts(t *testing.T) {
	left := map[string]any{"a": 1, "p": map[string]any{"x": 1, "y": 2}, "l": []any{1, 2}}
	right := map[string]any{"b": 2, "p": map[string]any{"y": 3, "z": 4}, "l": []any{3}}
	want := map[string]any{"a": 1, "b": 2, "p": map[string]any{"x": 1, "y": 3, "z": 4}, "l": []any{3}}
	if got := mergeDicts(left, right); !reflect.DeepEqual(got, want) {
		t.Errorf("mergeDicts = %v", got)
	}
}

const ibanGen = `{"AA": {"country": "AA", "bban_spec": "4!n", "bban_length": 4, "iban_spec": "AA2!n4!n",
 "iban_length": 8, "in_sepa_zone": true, "positions": {"bank_code": [0, 2], "account_code": [2, 4]}}}`

func testFS(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, data := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(data)}
	}
	return fsys
}

func TestLoadSynthetic(t *testing.T) {
	fsys := testFS(map[string]string{
		"iban_registry/generated.json": ibanGen,
		"iban_registry/overwrite.json": `{"AA": {"positions": {"bank_code": [0, 1], "bogus": [1, 2]},
			"bic_lookup_components": ["bank_code", "nope", 3], "default_currency_code": "EUR", "default_x": 5},
			"BB": {"country": "BB", "bban_spec": "2!c", "bban_length": 2, "iban_spec": "BB2!n2!c", "iban_length": 6}}`,
		"bank_registry/generated_aa.json": `[
			{"country_code": "AA", "bic": "AAAAAA22XXX", "bank_code": "01", "name": "One", "primary": true},
			{"country_code": "AA", "bic": null, "bank_code": "02", "name": "No BIC"},
			{"country_code": "AA", "bic": "", "bank_code": null, "name": "Nothing"}]`,
		"bank_registry/manual_aa.v2.json": `{"expand_from": "bank_codes", "expand_into": "bank_code", "entries": [
			{"country_code": "AA", "bic": "AAAAAA22", "bank_codes": ["01", "03"], "name": "Two", "short_name": "2",
			 "status": "merged", "legacy_bic": "OLDBAA22XXX", "successor_bank_code": "01", "checksum_algo": null},
			{"country_code": "AA", "bic": "BBBBAA22", "bank_codes": ["01"], "name": "Three", "primary": true}]}`,
		"bank_registry/readme.txt": "ignored",
	})
	r, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}

	aa, ok := r.Spec("AA")
	if !ok {
		t.Fatal("AA missing")
	}
	if aa.Positions[BankCode] != [2]int{0, 1} || aa.Positions[AccountCode] != [2]int{2, 4} || aa.Positions[BranchCode] != [2]int{} {
		t.Errorf("AA positions = %v", aa.Positions)
	}
	if _, ok := aa.Positions["bogus"]; ok {
		t.Error("unknown component kept")
	}
	if !reflect.DeepEqual(aa.BICLookupComponents, []string{BankCode}) {
		t.Errorf("AA lookup = %v", aa.BICLookupComponents)
	}
	if !reflect.DeepEqual(aa.Defaults, map[string]string{"default_currency_code": "EUR", "default_x": "5"}) {
		t.Errorf("AA defaults = %v", aa.Defaults)
	}
	if !aa.InSEPAZone || aa.Country != "AA" || aa.IBANSpec != "AA2!n4!n" {
		t.Errorf("AA = %+v", aa)
	}
	bb, _ := r.Spec("BB")
	if bb.InSEPAZone || bb.Aspirational || !reflect.DeepEqual(bb.BICLookupComponents, []string{BankCode}) {
		t.Errorf("BB = %+v", bb)
	}

	// generated_* before manual_*, v2 entries expanded in order.
	var got []string
	for _, b := range r.BanksByCode("AA", "01") {
		got = append(got, b.Name)
	}
	if !reflect.DeepEqual(got, []string{"One", "Two", "Three"}) {
		t.Errorf("AA/01 = %v", got)
	}
	one := r.BanksByCode("AA", "01")[0]
	if one.BIC != "AAAAAA22" || !one.Primary || one.ChecksumAlgo != "default" || one.Status != StatusActive {
		t.Errorf("One = %+v", one)
	}
	two := r.BanksByCode("AA", "03")
	if len(two) != 1 || two[0].Primary || two[0].Status != StatusMerged || two[0].LegacyBIC != "OLDBAA22" ||
		two[0].SuccessorBankCode != "01" || two[0].ShortName != "2" || two[0].ChecksumAlgo != "" {
		t.Errorf("Two = %+v", two)
	}
	// AAAAAA22XXX and AAAAAA22 are the same canonical BIC; the legacy BIC finds the merged bank.
	if n := len(r.BanksByBIC("AAAAAA22")); n != 3 {
		t.Errorf("AAAAAA22: %d banks, want 3", n)
	}
	if b := r.BanksByBIC("oldbaa22"); len(b) != 2 || b[0].Name != "Two" {
		t.Errorf("OLDBAA22 = %+v", b)
	}
	if len(r.BanksByCode("AA", "")) != 0 || len(r.BanksByCountry("AA")) != 6 {
		t.Errorf("empty code indexed or wrong count: %d", len(r.BanksByCountry("AA")))
	}
	if !reflect.DeepEqual(r.Countries(), []string{"AA"}) {
		t.Errorf("Countries = %v", r.Countries())
	}
}

func TestLoadErrors(t *testing.T) {
	okBank := `[{"country_code": "AA", "bic": "AAAAAA22", "bank_code": "01", "name": "One"}]`
	cases := map[string]map[string]string{
		"no iban registry":   {"bank_registry/generated_aa.json": okBank},
		"iban bad json":      {"iban_registry/generated.json": `{"AA": `},
		"iban not object":    {"iban_registry/generated.json": `[]`},
		"spec not object":    {"iban_registry/generated.json": `{"AA": 1}`},
		"spec no bban_spec":  {"iban_registry/generated.json": `{"AA": {"bban_length": 4, "iban_spec": "x", "iban_length": 8}}`},
		"spec no length":     {"iban_registry/generated.json": `{"AA": {"bban_spec": "4!n", "bban_length": 4, "iban_spec": "x"}}`},
		"spec bad position":  {"iban_registry/generated.json": `{"AA": {"bban_spec": "4!n", "bban_length": 4, "iban_spec": "x", "iban_length": 8, "positions": {"bank_code": [1]}}}`},
		"spec positions str": {"iban_registry/generated.json": `{"AA": {"bban_spec": "4!n", "bban_length": 4, "iban_spec": "x", "iban_length": 8, "positions": "x"}}`},
		"spec bad regex":     {"iban_registry/generated.json": `{"AA": {"bban_spec": "5000!n", "bban_length": 4, "iban_spec": "x", "iban_length": 8}}`},
		"spec sepa string":   {"iban_registry/generated.json": `{"AA": {"bban_spec": "4!n", "bban_length": 4, "iban_spec": "x", "iban_length": 8, "in_sepa_zone": "yes"}}`},
		"bank bad json":      {"bank_registry/generated_aa.json": `[{`},
		"bank not list":      {"bank_registry/generated_aa.json": `{}`},
		"bank no name":       {"bank_registry/generated_aa.json": `[{"country_code": "AA", "bic": "X", "bank_code": "01"}]`},
		"bank no bic key":    {"bank_registry/generated_aa.json": `[{"country_code": "AA", "bank_code": "01", "name": "n"}]`},
		"bank bic number":    {"bank_registry/generated_aa.json": `[{"country_code": "AA", "bic": 5, "bank_code": "01", "name": "n"}]`},
		"bank bad status":    {"bank_registry/generated_aa.json": `[{"country_code": "AA", "bic": "X", "bank_code": "01", "name": "n", "status": "gone"}]`},
		"bank null status":   {"bank_registry/generated_aa.json": `[{"country_code": "AA", "bic": "X", "bank_code": "01", "name": "n", "status": null}]`},
		"bank primary str":   {"bank_registry/generated_aa.json": `[{"country_code": "AA", "bic": "X", "bank_code": "01", "name": "n", "primary": "yes"}]`},
		"v2 no expand_from":  {"bank_registry/generated_aa.v2.json": `{"expand_into": "bank_code", "entries": []}`},
		"v2 no entries":      {"bank_registry/generated_aa.v2.json": `{"expand_from": "a", "expand_into": "b"}`},
		"v2 entry no src":    {"bank_registry/generated_aa.v2.json": `{"expand_from": "bank_codes", "expand_into": "bank_code", "entries": [{"name": "n"}]}`},
		"v2 src not list":    {"bank_registry/generated_aa.v2.json": `{"expand_from": "bank_codes", "expand_into": "bank_code", "entries": [{"bank_codes": 1}]}`},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			if _, ok := files["iban_registry/generated.json"]; !ok && name != "no iban registry" {
				files["iban_registry/generated.json"] = ibanGen
			}
			r, err := Load(testFS(files))
			if err == nil {
				t.Fatalf("Load succeeded: %+v", r)
			}
			if strings.TrimSpace(err.Error()) == "" {
				t.Error("empty error")
			}
		})
	}
}

func BenchmarkLoad(b *testing.B) {
	fsys := os.DirFS("../../data")
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Load(fsys); err != nil {
			b.Fatal(err)
		}
	}
}

// FuzzLoad checks that malformed registry files produce errors, never panics.
func FuzzLoad(f *testing.F) {
	f.Add(ibanGen, `[{"country_code": "AA", "bic": "AAAAAA22XXX", "bank_code": "01", "name": "One"}]`, false)
	f.Add(`{"AA": {"bban_spec": "3n", "bban_length": 3, "iban_spec": "x", "iban_length": 7, "positions": {"bank_code": [0, 1]}}}`,
		`{"expand_from": "bank_codes", "expand_into": "bank_code", "entries": [{"bank_codes": ["1"], "bic": "ß", "name": "n", "country_code": "AA"}]}`, true)
	f.Fuzz(func(t *testing.T, iban, bank string, v2 bool) {
		bankFile := "bank_registry/generated_aa.json"
		if v2 {
			bankFile = "bank_registry/generated_aa.v2.json"
		}
		r, err := Load(testFS(map[string]string{"iban_registry/generated.json": iban, bankFile: bank}))
		if err != nil {
			return
		}
		for _, b := range r.BanksByCountry("AA") {
			r.BanksByBIC(b.BIC)
			r.BanksByCode("AA", b.BankCode)
		}
		r.BanksByBIC(bank)
		r.Spec("AA")
	})
}
