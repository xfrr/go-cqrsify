package valueobject

import (
	"errors"
	"fmt"
	"strings"
)

var _ ValueObject = (*Address)(nil)

var (
	ErrEmptyStreet  = ValidationError{Field: "street", Message: errMsgCannotBeEmpty}
	ErrEmptyCity    = ValidationError{Field: "city", Message: errMsgCannotBeEmpty}
	ErrEmptyState   = ValidationError{Field: "state", Message: errMsgCannotBeEmpty}
	ErrEmptyZipCode = ValidationError{Field: "zipCode", Message: errMsgCannotBeEmpty}
	ErrEmptyCountry = ValidationError{Field: "country", Message: errMsgCannotBeEmpty}
)

// Address value object
type Address struct {
	BaseValueObject
	street  string
	city    string
	state   string
	zipCode string
	country string
}

// NewAddress creates a new Address value object
func NewAddress(street, city, state, zipCode, country string) (Address, error) {
	addr := Address{
		street:  strings.TrimSpace(street),
		city:    strings.TrimSpace(city),
		state:   strings.TrimSpace(state),
		zipCode: strings.TrimSpace(zipCode),
		country: strings.TrimSpace(country),
	}
	if err := addr.Validate(); err != nil {
		return Address{}, err
	}
	return addr, nil
}

func (a Address) Street() string  { return a.street }
func (a Address) City() string    { return a.city }
func (a Address) State() string   { return a.state }
func (a Address) ZipCode() string { return a.zipCode }
func (a Address) Country() string { return a.country }

func (a Address) String() string {
	return fmt.Sprintf("%s, %s, %s %s, %s", a.street, a.city, a.state, a.zipCode, a.country)
}

func (a Address) Validate() error {
	var errs []ValidationError

	if a.street == "" {
		errs = append(errs, ErrEmptyStreet)
	}
	if a.city == "" {
		errs = append(errs, ErrEmptyCity)
	}
	if a.state == "" {
		errs = append(errs, ErrEmptyState)
	}
	if a.zipCode == "" {
		errs = append(errs, ErrEmptyZipCode)
	}
	if a.country == "" {
		errs = append(errs, ErrEmptyCountry)
	}

	return ValidationErrors(errs)
}

func (a Address) Equals(other ValueObject) bool {
	if otherAddr, ok := other.(Address); ok {
		return a.street == otherAddr.street &&
			a.city == otherAddr.city &&
			a.state == otherAddr.state &&
			a.zipCode == otherAddr.zipCode &&
			a.country == otherAddr.country
	}
	return false
}

func IsEmptyStreetError(err error) bool {
	switch {
	case errors.Is(err, ErrEmptyStreet):
		return true
	case IsMultiValidationError(err):
		var merr MultiValidationError
		_ = errors.As(err, &merr)
		return merr.Contains(ErrEmptyStreet)
	}
	return false
}

func IsEmptyCityError(err error) bool {
	switch {
	case errors.Is(err, ErrEmptyCity):
		return true
	case IsMultiValidationError(err):
		var merr MultiValidationError
		_ = errors.As(err, &merr)
		return merr.Contains(ErrEmptyCity)
	}
	return false
}

func IsEmptyStateError(err error) bool {
	switch {
	case errors.Is(err, ErrEmptyState):
		return true
	case IsMultiValidationError(err):
		var merr MultiValidationError
		_ = errors.As(err, &merr)
		return merr.Contains(ErrEmptyState)
	}
	return false
}

func IsEmptyZipCodeError(err error) bool {
	switch {
	case errors.Is(err, ErrEmptyZipCode):
		return true
	case IsMultiValidationError(err):
		var merr MultiValidationError
		_ = errors.As(err, &merr)
		return merr.Contains(ErrEmptyZipCode)
	}
	return false
}

func IsEmptyCountryError(err error) bool {
	switch {
	case errors.Is(err, ErrEmptyCountry):
		return true
	case IsMultiValidationError(err):
		var merr MultiValidationError
		_ = errors.As(err, &merr)
		return merr.Contains(ErrEmptyCountry)
	}
	return false
}
