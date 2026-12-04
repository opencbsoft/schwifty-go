package schwifty

import "errors"

// schwiftyError is the shared part of the validation errors, the Go
// counterpart of exceptions.SchwiftyException.
type schwiftyError struct{ msg string }

func (e *schwiftyError) Error() string { return e.msg }

// pythonError is implemented by every validation error.
type pythonError interface {
	error
	pythonType() string
}

// InvalidLengthError is exceptions.InvalidLength: the input does not have
// the length of its specification.
type InvalidLengthError struct{ schwiftyError }

func (*InvalidLengthError) pythonType() string { return "InvalidLength" }

// InvalidStructureError is exceptions.InvalidStructure: the input contains
// unexpected characters, or an IBAN's BBAN does not match its country's format.
type InvalidStructureError struct{ schwiftyError }

func (*InvalidStructureError) pythonType() string { return "InvalidStructure" }

// InvalidCountryCodeError is exceptions.InvalidCountryCode: the country code
// is unknown (for an IBAN: has no IBAN specification).
type InvalidCountryCodeError struct{ schwiftyError }

func (*InvalidCountryCodeError) pythonType() string { return "InvalidCountryCode" }

// InvalidChecksumDigitsError is exceptions.InvalidChecksumDigits: the IBAN
// check digits (characters 3 and 4) are wrong.
type InvalidChecksumDigitsError struct{ schwiftyError }

func (*InvalidChecksumDigitsError) pythonType() string { return "InvalidChecksumDigits" }

// ErrorType returns the name of the Python exception class that schwifty
// raises for err, e.g. "InvalidLength", or "" if err is not a validation error
// (such as nil or a failure to load the embedded registry).
func ErrorType(err error) string {
	var pe pythonError
	if errors.As(err, &pe) {
		return pe.pythonType()
	}
	return ""
}
