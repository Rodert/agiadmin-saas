package payment

import (
	"strconv"
	"strings"
)

func decimalAmount(minor int64, scale uint8) string {
	digits := strconv.FormatInt(minor, 10)
	if scale == 0 {
		return digits
	}
	if padding := int(scale) + 1 - len(digits); padding > 0 {
		digits = strings.Repeat("0", padding) + digits
	}
	at := len(digits) - int(scale)
	return digits[:at] + "." + digits[at:]
}

func minorAmount(value string, scale uint8) (int64, error) {
	whole, fraction, hasPoint := strings.Cut(value, ".")
	if whole == "" || (hasPoint && fraction == "") || len(fraction) > int(scale) {
		return 0, ErrUnverified
	}
	digits := whole + fraction
	for _, digit := range digits {
		if digit < '0' || digit > '9' {
			return 0, ErrUnverified
		}
	}
	minor, err := strconv.ParseInt(digits+strings.Repeat("0", int(scale)-len(fraction)), 10, 64)
	if err != nil || minor <= 0 {
		return 0, ErrUnverified
	}
	return minor, nil
}

func singleValues(form map[string][]string) bool {
	for _, values := range form {
		if len(values) != 1 {
			return false
		}
	}
	return true
}
