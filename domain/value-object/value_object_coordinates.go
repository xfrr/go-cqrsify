package valueobject

import (
	"errors"
	"fmt"
	"math"
)

var _ ValueObject = (*Coordinates)(nil)

var (
	ErrInvalidLatitude  = ValidationError{Field: "latitude", Message: "must be between -90 and 90"}
	ErrInvalidLongitude = ValidationError{Field: "longitude", Message: "must be between -180 and 180"}
)

// Coordinates value object
type Coordinates struct {
	BaseValueObject

	latitude  float64
	longitude float64
}

// NewCoordinates creates a new Coordinates value object
func NewCoordinates(latitude, longitude float64) (Coordinates, error) {
	coords := Coordinates{
		latitude:  latitude,
		longitude: longitude,
	}
	if err := coords.Validate(); err != nil {
		return Coordinates{}, err
	}
	return coords, nil
}

func (c Coordinates) Latitude() float64  { return c.latitude }
func (c Coordinates) Longitude() float64 { return c.longitude }
func (c Coordinates) Equals(vo ValueObject) bool {
	if other, ok := vo.(Coordinates); ok {
		return c.latitude == other.latitude && c.longitude == other.longitude
	}
	return false
}

func (c Coordinates) String() string {
	return fmt.Sprintf("Latitude: %.6f, Longitude: %.6f", c.latitude, c.longitude)
}

func (c Coordinates) IsZero() bool {
	return c.latitude == 0 && c.longitude == 0
}

func (c Coordinates) Validate() error {
	var errs []ValidationError

	if math.IsNaN(c.latitude) || math.IsInf(c.latitude, 0) || c.latitude < -90 || c.latitude > 90 {
		errs = append(errs, ErrInvalidLatitude)
	}
	if math.IsNaN(c.longitude) || math.IsInf(c.longitude, 0) || c.longitude < -180 || c.longitude > 180 {
		errs = append(errs, ErrInvalidLongitude)
	}

	return ValidationErrors(errs)
}

func IsInvalidLatitudeError(err error) bool {
	switch {
	case errors.Is(err, ErrInvalidLatitude):
		return true
	case IsMultiValidationError(err):
		var multiErr MultiValidationError
		_ = errors.As(err, &multiErr)
		return multiErr.Contains(ErrInvalidLatitude)
	}
	return false
}

func IsInvalidLongitudeError(err error) bool {
	switch {
	case errors.Is(err, ErrInvalidLongitude):
		return true
	case IsMultiValidationError(err):
		var multiErr MultiValidationError
		_ = errors.As(err, &multiErr)
		return multiErr.Contains(ErrInvalidLongitude)
	}
	return false
}
