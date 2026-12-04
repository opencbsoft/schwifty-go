// Package registry loads schwifty's IBAN and bank registries.
//
// It follows schwifty/registry.py of the release recorded in SCHWIFTY_VERSION
// (2026.11.4). Line references in comments point into that file.
//
// Loading is eager: Load reads and validates every registry file, so a
// malformed file is reported by Load and lookups never fail. schwifty loads
// each registry lazily and reports a malformed entry only when it is used.
package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// BBAN components, the values of schwifty.domain.Component, in its order.
const (
	AccountID              = "account_id"
	AccountType            = "account_type"
	AccountCode            = "account_code"
	AccountHolderID        = "account_holder_id"
	CurrencyCode           = "currency_code"
	BankCode               = "bank_code"
	BranchCode             = "branch_code"
	NationalChecksumDigits = "national_checksum_digits"
)

// Components lists the BBAN components in the order of schwifty.domain.Component.
var Components = []string{
	AccountID, AccountType, AccountCode, AccountHolderID,
	CurrencyCode, BankCode, BranchCode, NationalChecksumDigits,
}

// Bank statuses, the values of schwifty.domain.BankStatus.
const (
	StatusActive   = "active"
	StatusMerged   = "merged"
	StatusClosed   = "closed"
	StatusDelisted = "delisted"
)

// Spec is the IBAN specification of a country, schwifty.domain.IBANSpec as
// built by Registry._parse_iban_spec (registry.py:153-189).
//
// The maps and slices are shared with the registry and must not be modified.
type Spec struct {
	Country    string
	Length     int // iban_length
	BBANLength int
	BBANSpec   string
	IBANSpec   string
	BBANRegex  *regexp.Regexp
	InSEPAZone bool
	// Aspirational: the country uses IBANs without being in the SWIFT IBAN registry.
	Aspirational bool
	// Positions holds the [start, end) range of every component in Components
	// within the BBAN; [0, 0] where the registry has none, as in schwifty
	// (Range(0, 0), registry.py:156-161).
	Positions map[string][2]int
	// BICLookupComponents are the components whose values, concatenated, form
	// the bank code looked up in the bank registry. ["bank_code"] unless the
	// registry says otherwise; unknown names are dropped, so it can be empty,
	// in which case schwifty (bban.py) falls back to ["bank_code"].
	BICLookupComponents []string
	// Defaults holds the default_* fields, e.g. default_currency_code.
	Defaults map[string]string
}

// Bank is a bank record, schwifty.domain.Bank as built by Registry._parse_bank
// (registry.py:191-208). Absent optional fields are empty strings.
type Bank struct {
	CountryCode string
	BIC         string // canonical form: 8 characters for a primary office
	BankCode    string
	Name        string
	ShortName   string
	Primary     bool
	// ChecksumAlgo is "default" when the record has none.
	ChecksumAlgo      string
	Status            string // one of the Status* constants
	SuccessorBankCode string
	LegacyName        string
	LegacyBIC         string // canonical form
}

type countryBanks struct {
	banks      []Bank
	byBankCode map[string][]int32
	byBIC      map[string][]int32
}

// Registry holds the loaded registries. It is safe for concurrent use.
type Registry struct {
	specs     map[string]Spec
	banks     map[string]*countryBanks
	countries []string
}

// Load reads iban_registry/*.json and bank_registry/*.json from fsys.
func Load(fsys fs.FS) (*Registry, error) {
	specs, err := loadIBAN(fsys)
	if err != nil {
		return nil, err
	}
	r := &Registry{specs: specs, banks: map[string]*countryBanks{}}
	if err := r.loadBanks(fsys); err != nil {
		return nil, err
	}
	return r, nil
}

// Spec returns the IBAN specification of country. The country code is matched
// exactly, as schwifty does (registry.py:143, spec[country_code]): "ro" is not
// found.
func (r *Registry) Spec(country string) (Spec, bool) {
	s, ok := r.specs[country]
	return s, ok
}

// Countries returns the codes of the countries that have a bank registry, in
// schwifty's order (get_countries, registry.py:231 and 241-249): by first
// appearance in the sorted file names, so generated_* countries come first.
func (r *Registry) Countries() []string { return slices.Clone(r.countries) }

// BanksByCountry returns all banks of country, retired ones included, in
// registry order (see BanksByCode). The country code is matched exactly.
func (r *Registry) BanksByCountry(country string) []Bank {
	cb := r.banks[country]
	if cb == nil {
		return nil
	}
	return slices.Clone(cb.banks)
}

// BanksByCode returns the banks of bankCode in country, or nil.
//
// Both codes are matched exactly, as in Registry.get_banks_by_code
// (registry.py:213-214): the bank files are indexed by the upper-case country
// code of their file name, so a lower-case country code finds nothing.
//
// The order is the registry order of _get_country_banks (registry.py:251-274):
// the country's files sorted by name (so generated_* before manual_*), the
// records of each file in file order, and a .v2 record expanded into one
// record per bank code in the order of its list. schwifty does not rank
// here; its callers do (BIC.candidates_from_bank_code / from_bank_code sort
// by domain.lookup_rank, descending).
func (r *Registry) BanksByCode(country, bankCode string) []Bank {
	cb := r.banks[country]
	if cb == nil {
		return nil
	}
	return cb.pick(cb.byBankCode[bankCode])
}

// BanksByBIC returns the banks of bic, or nil.
//
// As in Registry.get_banks_by_bic (registry.py:216-222), only the bank
// registry of the BIC's own country (characters 5-6, upper-cased) is searched,
// and the BIC is upper-cased and canonicalised, so BTRLRO22, BTRLRO22XXX and
// btrlro22xxx find the same banks. A merged bank is also found by its legacy
// BIC. The order is the registry order (see BanksByCode); BIC.banks sorts it
// by (name, bank_code) and then by lookup_rank.
func (r *Registry) BanksByBIC(bic string) []Bank {
	cb := r.banks[pyUpper(runeSlice(bic, 4, 6))]
	if cb == nil {
		return nil
	}
	return cb.pick(cb.byBIC[canonicalBIC(pyUpper(bic))])
}

func (cb *countryBanks) pick(idx []int32) []Bank {
	if len(idx) == 0 {
		return nil
	}
	out := make([]Bank, len(idx))
	for i, j := range idx {
		out[i] = cb.banks[j]
	}
	return out
}

// canonicalBIC is domain.canonical_bic: the first 8 characters if the branch
// code is absent or "XXX". Python slices code points, so this does too.
func canonicalBIC(bic string) string {
	if utf8.RuneCountInString(bic) <= 8 {
		return bic
	}
	if rest := runeSlice(bic, 8, -1); rest == "XXX" {
		return runeSlice(bic, 0, 8)
	}
	return bic
}

// runeSlice is Python's s[start:end] for 0 <= start <= end; end < 0 means to
// the end.
func runeSlice(s string, start, end int) string {
	i, from, to := 0, len(s), len(s)
	for pos := range s {
		if i == start {
			from = pos
		}
		if i == end {
			to = pos
			break
		}
		i++
	}
	if from > to {
		return ""
	}
	return s[from:to]
}

// pyUpper is str.upper as far as it can produce ASCII: besides the simple
// mappings of strings.ToUpper, Python applies the unconditional multi-letter
// mappings of SpecialCasing.txt, of which these yield ASCII letters.
var pyUpperSpecial = strings.NewReplacer(
	"ß", "SS", "ﬀ", "FF", "ﬁ", "FI", "ﬂ", "FL", "ﬃ", "FFI", "ﬄ", "FFL", "ﬅ", "ST", "ﬆ", "ST",
)

func pyUpper(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return strings.ToUpper(pyUpperSpecial.Replace(s))
		}
	}
	return strings.ToUpper(s)
}

var specRe = regexp.MustCompile(`([0-9]+)(!)?([nace])`)

var specToRe = map[string]string{"n": `\d`, "a": `[A-Z]`, "c": `[A-Za-z0-9]`, "e": ` `}

// ConvertBBANSpecToRegex is convert_bban_spec_to_regex (registry.py:33-43):
// each <count>[!]<type> becomes the class of the type (n digit, a upper-case
// letter, c letter or digit, e space) repeated exactly count times with "!",
// 1 to count times without; other characters are kept as they are.
func ConvertBBANSpecToRegex(spec string) string {
	var b strings.Builder
	b.WriteByte('^')
	last := 0
	for _, m := range specRe.FindAllStringSubmatchIndex(spec, -1) {
		b.WriteString(spec[last:m[0]])
		count := spec[m[2]:m[3]]
		b.WriteString(specToRe[spec[m[6]:m[7]]])
		if m[4] >= 0 {
			b.WriteString("{" + count + "}")
		} else {
			b.WriteString("{1," + count + "}")
		}
		last = m[1]
	}
	b.WriteString(spec[last:])
	b.WriteByte('$')
	return b.String()
}

// jsonFiles is sorted(directory.glob("*.json")) (registry.py:115, 244):
// fs.ReadDir sorts by file name, which orders like Python's string comparison.
func jsonFiles(fsys fs.FS, dir string) ([]string, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// isV2 is entry.stem.endswith("v2") (registry.py:119, 259).
func isV2(name string) bool { return strings.HasSuffix(strings.TrimSuffix(name, ".json"), "v2") }

// readJSON reads a registry file. Python opens it with encoding="utf-8", which
// rejects invalid UTF-8; encoding/json would silently replace it.
func readJSON(fsys fs.FS, name string) ([]byte, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("%s: invalid UTF-8", name)
	}
	return data, nil
}

// mergeDicts is merge_dicts (registry.py:52-64): keys of both sides are merged
// recursively where both values are objects, otherwise the right value wins.
func mergeDicts(left, right map[string]any) map[string]any {
	merged := make(map[string]any, len(left)+len(right))
	for k, lv := range left {
		merged[k] = lv
	}
	for k, rv := range right {
		lm, lok := left[k].(map[string]any)
		rm, rok := rv.(map[string]any)
		if lok && rok {
			merged[k] = mergeDicts(lm, rm)
		} else {
			merged[k] = rv
		}
	}
	return merged
}

// loadIBAN is Registry._get("iban") (registry.py:109-137): every
// iban_registry/*.json in sorted order (generated.json, then overwrite.json)
// merged with merge_dicts, so overwrite.json wins field by field and nested
// objects such as positions are merged key by key; then every country is
// parsed as in _parse_iban_spec.
func loadIBAN(fsys fs.FS) (map[string]Spec, error) {
	const dir = "iban_registry"
	names, err := jsonFiles(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("failed to load registry iban: %w", err)
	}
	var data map[string]any
	for _, name := range names {
		p := path.Join(dir, name)
		if isV2(name) {
			// parse_v2 would turn the registry into a list, which the "iban"
			// registry rejects (assert isinstance(data, dict), registry.py:132).
			return nil, fmt.Errorf("%s: v2 format not supported for the IBAN registry", p)
		}
		raw, err := readJSON(fsys, p)
		if err != nil {
			return nil, err
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var chunk any
		if err := dec.Decode(&chunk); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if dec.More() {
			return nil, fmt.Errorf("%s: trailing data", p)
		}
		m, ok := chunk.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: not a JSON object", p)
		}
		if data == nil {
			data = m
		} else {
			data = mergeDicts(data, m)
		}
	}
	if data == nil {
		return nil, errors.New("failed to load registry iban: no files")
	}
	specs := make(map[string]Spec, len(data))
	for country, v := range data {
		s, err := parseSpec(country, v)
		if err != nil {
			return nil, fmt.Errorf("iban registry %q: %w", country, err)
		}
		specs[country] = s
	}
	return specs, nil
}

// truthy is Python's bool() for decoded JSON values.
func truthy(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case json.Number:
		f, err := v.Float64()
		return err != nil || f != 0
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}

func jsonInt(v any) (int, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := strconv.Atoi(string(n))
	return i, err == nil
}

func optBool(m map[string]any, key string) (bool, error) {
	switch v := m[key].(type) {
	case nil:
		return false, nil
	case bool:
		return v, nil
	}
	return false, fmt.Errorf("%s: not a boolean", key)
}

// parseSpec is _parse_iban_spec (registry.py:153-189) plus add_bban_regex
// (46-49). It is stricter about types than Python, which stores whatever the
// JSON holds: booleans must be booleans and lengths integers.
func parseSpec(country string, v any) (Spec, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return Spec{}, errors.New("not a JSON object")
	}
	s := Spec{Country: country}
	var err error
	if s.BBANSpec, ok = m["bban_spec"].(string); !ok {
		return Spec{}, errors.New("bban_spec: missing or not a string")
	}
	if s.IBANSpec, ok = m["iban_spec"].(string); !ok {
		return Spec{}, errors.New("iban_spec: missing or not a string")
	}
	if s.BBANLength, ok = jsonInt(m["bban_length"]); !ok {
		return Spec{}, errors.New("bban_length: missing or not an integer")
	}
	if s.Length, ok = jsonInt(m["iban_length"]); !ok {
		return Spec{}, errors.New("iban_length: missing or not an integer")
	}
	if s.InSEPAZone, err = optBool(m, "in_sepa_zone"); err != nil {
		return Spec{}, err
	}
	if s.Aspirational, err = optBool(m, "aspirational"); err != nil {
		return Spec{}, err
	}
	if s.BBANRegex, err = regexp.Compile(ConvertBBANSpecToRegex(s.BBANSpec)); err != nil {
		return Spec{}, fmt.Errorf("bban_spec %q: %w", s.BBANSpec, err)
	}

	// data.get("positions", {}): an explicit null fails in Python too.
	rawPos := map[string]any{}
	if p, present := m["positions"]; present {
		if rawPos, ok = p.(map[string]any); !ok {
			return Spec{}, errors.New("positions: not a JSON object")
		}
	}
	s.Positions = make(map[string][2]int, len(Components))
	for _, comp := range Components {
		coords := rawPos[comp]
		if !truthy(coords) {
			s.Positions[comp] = [2]int{}
			continue
		}
		list, ok := coords.([]any)
		if !ok || len(list) < 2 {
			return Spec{}, fmt.Errorf("positions.%s: want [start, end]", comp)
		}
		start, ok1 := jsonInt(list[0])
		end, ok2 := jsonInt(list[1])
		if !ok1 || !ok2 {
			return Spec{}, fmt.Errorf("positions.%s: want integers", comp)
		}
		s.Positions[comp] = [2]int{start, end}
	}

	// data.get("bic_lookup_components") or ["bank_code"]; unknown names are
	// skipped (suppress(ValueError)).
	s.BICLookupComponents = []string{}
	if raw := m["bic_lookup_components"]; truthy(raw) {
		list, ok := raw.([]any)
		if !ok {
			return Spec{}, errors.New("bic_lookup_components: not a list")
		}
		for _, x := range list {
			if name, ok := x.(string); ok && slices.Contains(Components, name) {
				s.BICLookupComponents = append(s.BICLookupComponents, name)
			}
		}
	} else {
		s.BICLookupComponents = append(s.BICLookupComponents, BankCode)
	}

	// {k: str(v) for k, v in data.items() if k.startswith("default_") and v is not None}
	s.Defaults = map[string]string{}
	for k, v := range m {
		if !strings.HasPrefix(k, "default_") || v == nil {
			continue
		}
		switch v := v.(type) {
		case string:
			s.Defaults[k] = v
		case json.Number:
			s.Defaults[k] = v.String()
		case bool:
			s.Defaults[k] = map[bool]string{true: "True", false: "False"}[v]
		default:
			return Spec{}, fmt.Errorf("%s: not a scalar", k)
		}
	}
	return s, nil
}

// fileCountry is path.name.split(".")[0].rsplit("_", 1)[-1].upper()
// (registry.py:246).
func fileCountry(name string) string {
	stem, _, _ := strings.Cut(name, ".")
	if i := strings.LastIndex(stem, "_"); i >= 0 {
		stem = stem[i+1:]
	}
	return pyUpper(stem)
}

// loadBanks is _bank_files and _get_country_banks (registry.py:241-274) for
// every country at once.
func (r *Registry) loadBanks(fsys fs.FS) error {
	const dir = "bank_registry"
	names, err := jsonFiles(fsys, dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // schwifty: a country without files has no banks
		}
		return err
	}
	for _, name := range names {
		country := fileCountry(name)
		cb := r.banks[country]
		if cb == nil {
			cb = &countryBanks{byBankCode: map[string][]int32{}, byBIC: map[string][]int32{}}
			r.banks[country] = cb
			r.countries = append(r.countries, country)
		}
		p := path.Join(dir, name)
		entries, err := readBankFile(fsys, p, isV2(name))
		if err != nil {
			return err
		}
		for i, e := range entries {
			bank, err := parseBank(e)
			if err != nil {
				return fmt.Errorf("%s: record %d: %w", p, i, err)
			}
			idx := int32(len(cb.banks))
			cb.banks = append(cb.banks, bank)
			if bank.BankCode != "" {
				cb.byBankCode[bank.BankCode] = append(cb.byBankCode[bank.BankCode], idx)
			}
			if bank.BIC != "" {
				cb.byBIC[bank.BIC] = append(cb.byBIC[bank.BIC], idx)
			}
			// The BIC of a merged bank still resolves to its retired bank code.
			if bank.LegacyBIC != "" && bank.LegacyBIC != bank.BIC {
				cb.byBIC[bank.LegacyBIC] = append(cb.byBIC[bank.LegacyBIC], idx)
			}
		}
	}
	return nil
}

type record = map[string]json.RawMessage

// readBankFile returns the records of a bank file; a .v2 file is expanded by
// parse_v2 (registry.py:67-79): every entry loses its expand_from list, gets
// primary false unless it has one, and becomes one record per list value,
// stored under expand_into.
func readBankFile(fsys fs.FS, p string, v2 bool) ([]record, error) {
	raw, err := readJSON(fsys, p)
	if err != nil {
		return nil, err
	}
	if !v2 {
		var list []record
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		return list, nil
	}
	var doc struct {
		Entries    *[]record `json:"entries"`
		ExpandFrom *string   `json:"expand_from"`
		ExpandInto *string   `json:"expand_into"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	if doc.Entries == nil || doc.ExpandFrom == nil || doc.ExpandInto == nil {
		return nil, fmt.Errorf("%s: v2 file needs entries, expand_from and expand_into", p)
	}
	src, dst := *doc.ExpandFrom, *doc.ExpandInto
	var out []record
	for i, entry := range *doc.Entries {
		values, ok := entry[src]
		if !ok {
			return nil, fmt.Errorf("%s: entry %d: missing %q", p, i, src)
		}
		var list []json.RawMessage
		if err := json.Unmarshal(values, &list); err != nil || list == nil {
			return nil, fmt.Errorf("%s: entry %d: %q is not a list", p, i, src)
		}
		delete(entry, src)
		if _, ok := entry["primary"]; !ok {
			entry["primary"] = json.RawMessage("false")
		}
		for _, v := range list {
			rec := make(record, len(entry)+1)
			for k, x := range entry {
				rec[k] = x
			}
			rec[dst] = v
			out = append(out, rec)
		}
	}
	return out, nil
}

var errMissing = errors.New("missing")

// str decodes the string field key: errMissing if absent, "" if null.
func str(rec record, key string) (string, error) {
	raw, ok := rec[key]
	if !ok {
		return "", errMissing
	}
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' && bytes.IndexByte(raw, '\\') < 0 {
		return string(raw[1 : len(raw)-1]), nil // fast path, already validated
	}
	var s *string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("%s: not a string", key)
	}
	if s == nil {
		return "", nil
	}
	return *s, nil
}

// parseBank is _parse_bank (registry.py:191-208). country_code, bic,
// bank_code and name are required (Python raises KeyError); string fields
// must be strings or null.
func parseBank(rec record) (Bank, error) {
	if rec == nil {
		return Bank{}, errors.New("not a JSON object")
	}
	var b Bank
	var err error
	for _, f := range []struct {
		key      string
		dst      *string
		required bool
	}{
		{"country_code", &b.CountryCode, true},
		{"bic", &b.BIC, true},
		{"bank_code", &b.BankCode, true},
		{"name", &b.Name, true},
		{"short_name", &b.ShortName, false},
		{"successor_bank_code", &b.SuccessorBankCode, false},
		{"legacy_name", &b.LegacyName, false},
		{"legacy_bic", &b.LegacyBIC, false},
	} {
		*f.dst, err = str(rec, f.key)
		if err == errMissing {
			if f.required {
				return Bank{}, fmt.Errorf("%s: missing", f.key)
			}
			err = nil
		}
		if err != nil {
			return Bank{}, err
		}
	}
	b.BIC = canonicalBIC(b.BIC)
	b.LegacyBIC = canonicalBIC(b.LegacyBIC)

	// data.get("checksum_algo", "default"): an explicit null stays None.
	if b.ChecksumAlgo, err = str(rec, "checksum_algo"); err == errMissing {
		b.ChecksumAlgo = "default"
	} else if err != nil {
		return Bank{}, err
	}

	// BankStatus(data.get("status", BankStatus.ACTIVE)) rejects unknown values.
	if raw, ok := rec["status"]; ok {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil || bytes.Equal(raw, []byte("null")) {
			return Bank{}, errors.New("status: not a string")
		}
		switch s {
		case StatusActive, StatusMerged, StatusClosed, StatusDelisted:
			b.Status = s
		default:
			return Bank{}, fmt.Errorf("status: unknown value %q", s)
		}
	} else {
		b.Status = StatusActive
	}

	if raw, ok := rec["primary"]; ok {
		var p *bool
		if err := json.Unmarshal(raw, &p); err != nil {
			return Bank{}, errors.New("primary: not a boolean")
		}
		b.Primary = p != nil && *p
	}
	return b, nil
}
