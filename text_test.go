package schwifty

import (
	"encoding"
	"encoding/json"
	"errors"
	"testing"
)

var (
	_ encoding.TextMarshaler   = IBAN{}
	_ encoding.TextUnmarshaler = (*IBAN)(nil)
	_ encoding.TextMarshaler   = BIC{}
	_ encoding.TextUnmarshaler = (*BIC)(nil)
)

func TestIBANText(t *testing.T) {
	i, err := ParseIBAN("de89 3704 0044 0532 0130 00")
	if err != nil {
		t.Fatal(err)
	}
	text, err := i.MarshalText()
	if err != nil || string(text) != "DE89370400440532013000" {
		t.Fatalf("MarshalText = %q, %v; want the compact form", text, err)
	}
	var got IBAN
	if err := got.UnmarshalText([]byte("de89 3704 0044 0532 0130 00")); err != nil {
		t.Fatal(err)
	}
	if got != i {
		t.Errorf("UnmarshalText = %q, want %q", got, i)
	}
	// An invalid value returns ParseIBAN's error and leaves the IBAN as it was.
	err = got.UnmarshalText([]byte("DE89370400440532013001"))
	var e *InvalidChecksumDigitsError
	if !errors.As(err, &e) {
		t.Errorf("UnmarshalText(bad checksum) error = %v, want *InvalidChecksumDigitsError", err)
	}
	if got != i {
		t.Errorf("after a failed UnmarshalText the IBAN is %q, want %q", got, i)
	}
	if text, err := (IBAN{}).MarshalText(); err != nil || string(text) != "" {
		t.Errorf("zero IBAN MarshalText = %q, %v; want \"\"", text, err)
	}
	if err := new(IBAN).UnmarshalText(nil); err == nil {
		t.Error("UnmarshalText(\"\") succeeded, want ParseIBAN's error")
	}
}

func TestBICText(t *testing.T) {
	b, err := ParseBIC("btrl ro22")
	if err != nil {
		t.Fatal(err)
	}
	text, err := b.MarshalText()
	if err != nil || string(text) != "BTRLRO22" {
		t.Fatalf("MarshalText = %q, %v; want the compact form", text, err)
	}
	var got BIC
	if err := got.UnmarshalText([]byte("btrl ro22")); err != nil {
		t.Fatal(err)
	}
	if got != b {
		t.Errorf("UnmarshalText = %q, want %q", got, b)
	}
	err = got.UnmarshalText([]byte("BTRLRO2"))
	var e *InvalidLengthError
	if !errors.As(err, &e) {
		t.Errorf("UnmarshalText(short) error = %v, want *InvalidLengthError", err)
	}
	if got != b {
		t.Errorf("after a failed UnmarshalText the BIC is %q, want %q", got, b)
	}
	if text, err := (BIC{}).MarshalText(); err != nil || string(text) != "" {
		t.Errorf("zero BIC MarshalText = %q, %v; want \"\"", text, err)
	}
}

func TestJSONRoundTrip(t *testing.T) {
	type account struct {
		IBAN IBAN  `json:"iban"`
		BIC  BIC   `json:"bic"`
		Opt  *IBAN `json:"opt,omitempty"`
	}
	i, err := ParseIBAN("RO49 AAAA 1B31 0075 9384 0000")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParseBIC("BTRLRO22")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(account{IBAN: i, BIC: b})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"iban":"RO49AAAA1B31007593840000","bic":"BTRLRO22"}`; string(data) != want {
		t.Errorf("json.Marshal = %s, want %s", data, want)
	}
	var back account
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.IBAN != i || back.BIC != b || back.Opt != nil {
		t.Errorf("round trip = %+v, want %q %q <nil>", back, i, b)
	}
	// Input is normalised like ParseIBAN/ParseBIC.
	if err := json.Unmarshal([]byte(`{"iban":"ro49 aaaa 1b31 0075 9384 0000","bic":"btrl ro 22"}`), &back); err != nil {
		t.Fatal(err)
	}
	if back.IBAN != i || back.BIC != b {
		t.Errorf("normalised = %q %q, want %q %q", back.IBAN, back.BIC, i, b)
	}
	// Invalid values fail with the parse error.
	err = json.Unmarshal([]byte(`{"iban":"RO49AAAA1B31007593840001"}`), &back)
	var e *InvalidChecksumDigitsError
	if !errors.As(err, &e) {
		t.Errorf("json.Unmarshal(bad IBAN) error = %v, want *InvalidChecksumDigitsError", err)
	}
	err = json.Unmarshal([]byte(`{"bic":"BTRLXX22"}`), &back)
	var ce *InvalidCountryCodeError
	if !errors.As(err, &ce) {
		t.Errorf("json.Unmarshal(bad BIC) error = %v, want *InvalidCountryCodeError", err)
	}
}
