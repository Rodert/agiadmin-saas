package billing

import "testing"

func TestPointArithmeticUsesFourDecimalPlaces(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{name: "add", got: addPoints("1.125", "2.0007"), want: "3.1257"},
		{name: "subtract", got: subtractPoints("1", "2.0001"), want: "-1.0001"},
		{name: "negate", got: negatePoints("0.2501"), want: "-0.2501"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.got != test.want {
				t.Fatalf("got %s, want %s", test.got, test.want)
			}
		})
	}
}

func TestComparePointsUsesNumericValue(t *testing.T) {
	if got := comparePoints("1.2000", "1.2"); got != 0 {
		t.Fatalf("equivalent values compare as %d", got)
	}
	if got := comparePoints("1.2001", "1.2"); got <= 0 {
		t.Fatalf("greater value compare as %d", got)
	}
	if got := comparePoints("-0.0001", "0"); got >= 0 {
		t.Fatalf("negative value compare as %d", got)
	}
}

func TestSetImagePriceRejectsInvalidSettingsBeforeDatabaseAccess(t *testing.T) {
	valid := "1.25"
	invalid := "1.23456"
	tests := []struct {
		name     string
		scope    int64
		settings PriceSettings
	}{
		{name: "retail required", scope: 2, settings: PriceSettings{}},
		{name: "invalid retail precision", scope: 2, settings: PriceSettings{Retail: &invalid}},
		{name: "tenant cannot set supply price", scope: 2, settings: PriceSettings{Retail: &valid, Supply: &valid}},
		{name: "invalid supply precision", scope: 0, settings: PriceSettings{Retail: &valid, Supply: &invalid}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := SetImagePrice(t.Context(), nil, test.scope, 1, test.settings); err != ErrInput {
				t.Fatalf("SetImagePrice() error = %v, want %v", err, ErrInput)
			}
		})
	}
}
