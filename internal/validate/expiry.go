package validate

import (
	"fmt"
	"time"

	"github.com/symplegate/symplegate/internal/model"
)

// The limits of spec 001, Expiry and validation date: an expiry is close
// on the validation date and the 30 days after it, and an exemption may
// run for at most 180 days after it.
const (
	expiringDays     = 30
	maxExemptionDays = 180
)

// expiry is where a date lies from the validation date on.
type expiry int

const (
	// expiresLater is more than 30 days after the validation date.
	expiresLater expiry = iota
	// expired is before the validation date.
	expired
	// expiresSoon is the validation date or one of the 30 days after it.
	expiresSoon
)

// expiryDate reads an expires, false if it is not set or not a date, which
// SCHEMA reports.
func expiryDate(v model.Value[string]) (time.Time, bool) {
	if !v.Set() {
		return time.Time{}, false
	}
	d, err := time.Parse(time.DateOnly, v.V)
	return d, err == nil
}

// expiryOf says where a date lies from the validation date, both at
// midnight UTC. A date holds through the end of its day.
func expiryOf(date, now time.Time) expiry {
	switch {
	case date.Before(now):
		return expired
	case !date.After(now.AddDate(0, 0, expiringDays)):
		return expiresSoon
	}
	return expiresLater
}

// tooLong reports whether an exemption's expires lies more than 180 days
// after the validation date.
func tooLong(date, now time.Time) bool {
	return date.After(now.AddDate(0, 0, maxExemptionDays))
}

// until says how far a date lies after the validation date, both at
// midnight UTC; it is used for dates at most 30 days ahead.
func until(now, date time.Time) string {
	switch days := int(date.Sub(now).Hours() / 24); days {
	case 0:
		return "the validation date"
	case 1:
		return "in 1 day"
	default:
		return fmt.Sprintf("in %d days", days)
	}
}
