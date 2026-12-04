package schwifty_test

import (
	"fmt"

	schwifty "github.com/opencbsoft/schwifty-go"
)

func ExampleParseIBAN() {
	iban, err := schwifty.ParseIBAN("de89 3704 0044 0532 0130 00")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(iban.Compact())
	fmt.Println(iban.Formatted())
	fmt.Println(iban.CountryCode(), iban.BankCode(), iban.AccountCode())
	if bank, ok := iban.Bank(); ok {
		fmt.Println(bank.Name)
	}
	if bic, ok := iban.BIC(); ok {
		fmt.Println(bic)
	}

	_, err = schwifty.ParseIBAN("DE88 3704 0044 0532 0130 00")
	fmt.Println(schwifty.ErrorType(err)+":", err)
	// Output:
	// DE89370400440532013000
	// DE89 3704 0044 0532 0130 00
	// DE 37040044 0532013000
	// Commerzbank
	// COBADEFF
	// InvalidChecksumDigits: Invalid checksum digits
}

func ExampleParseBIC() {
	bic, err := schwifty.ParseBIC("btrl ro22")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(bic.Compact())
	fmt.Println(bic.Formatted())
	fmt.Println(bic.CountryCode(), bic.BankCode(), bic.LocationCode())
	if bank, ok := bic.Bank(); ok {
		fmt.Println(bank.Name)
	}

	_, err = schwifty.ParseBIC("BTRLRO2")
	fmt.Println(schwifty.ErrorType(err)+":", err)
	// Output:
	// BTRLRO22
	// BTRL RO 22
	// RO BTRL 22
	// Banca Transilvania SA
	// InvalidLength: Invalid length '7'
}
