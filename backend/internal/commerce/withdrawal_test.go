package commerce_test

import (
	"errors"
	"testing"

	"agiadmin/backend/internal/commerce"
)

func TestWithdrawalHappyPathAndRetry(t *testing.T) {
	steps := []struct {
		event commerce.WithdrawalEvent
		want  commerce.WithdrawalStatus
	}{
		{commerce.WithdrawalApprove, commerce.WithdrawalApproved},
		{commerce.WithdrawalBeginPayout, commerce.WithdrawalPaying},
		{commerce.WithdrawalMarkFailed, commerce.WithdrawalFailed},
		{commerce.WithdrawalRetryPayout, commerce.WithdrawalPaying},
		{commerce.WithdrawalMarkPaid, commerce.WithdrawalPaid},
	}
	status := commerce.WithdrawalPendingReview
	for _, step := range steps {
		next, err := commerce.TransitionWithdrawal(status, step.event)
		if err != nil || next != step.want {
			t.Fatalf("%s --%s--> %s, %v; want %s, nil", status, step.event, next, err, step.want)
		}
		status = next
	}
	if !status.IsTerminal() {
		t.Fatal("paid must be terminal")
	}
}

// Exhaustive: every status x event pair is either in the allowed table
// or rejected with ErrInvalidTransition.
func TestWithdrawalTransitionTableExhaustive(t *testing.T) {
	allowed := map[commerce.WithdrawalStatus]map[commerce.WithdrawalEvent]commerce.WithdrawalStatus{
		commerce.WithdrawalPendingReview: {
			commerce.WithdrawalApprove: commerce.WithdrawalApproved,
			commerce.WithdrawalReject:  commerce.WithdrawalRejected,
			commerce.WithdrawalCancel:  commerce.WithdrawalCancelled,
		},
		commerce.WithdrawalApproved: {
			commerce.WithdrawalBeginPayout: commerce.WithdrawalPaying,
			commerce.WithdrawalCancel:      commerce.WithdrawalCancelled,
		},
		commerce.WithdrawalPaying: {
			commerce.WithdrawalMarkPaid:   commerce.WithdrawalPaid,
			commerce.WithdrawalMarkFailed: commerce.WithdrawalFailed,
		},
		commerce.WithdrawalFailed: {
			commerce.WithdrawalRetryPayout: commerce.WithdrawalPaying,
			commerce.WithdrawalCancel:      commerce.WithdrawalCancelled,
		},
		commerce.WithdrawalPaid:      {},
		commerce.WithdrawalRejected:  {},
		commerce.WithdrawalCancelled: {},
	}
	events := []commerce.WithdrawalEvent{
		commerce.WithdrawalApprove, commerce.WithdrawalReject, commerce.WithdrawalCancel,
		commerce.WithdrawalBeginPayout, commerce.WithdrawalMarkPaid,
		commerce.WithdrawalMarkFailed, commerce.WithdrawalRetryPayout,
	}
	for status, byEvent := range allowed {
		if !status.Valid() {
			t.Fatalf("status %q should be valid", status)
		}
		terminal := status == commerce.WithdrawalPaid ||
			status == commerce.WithdrawalRejected || status == commerce.WithdrawalCancelled
		if status.IsTerminal() != terminal {
			t.Fatalf("status %q IsTerminal = %v; want %v", status, status.IsTerminal(), terminal)
		}
		for _, event := range events {
			want, ok := byEvent[event]
			got, err := commerce.TransitionWithdrawal(status, event)
			if ok {
				if err != nil || got != want {
					t.Fatalf("%s --%s--> %s, %v; want %s, nil", status, event, got, err, want)
				}
				if !commerce.CanTransitionWithdrawal(status, event) {
					t.Fatalf("CanTransitionWithdrawal(%s, %s) = false", status, event)
				}
			} else {
				if !errors.Is(err, commerce.ErrInvalidTransition) {
					t.Fatalf("%s --%s error = %v; want ErrInvalidTransition", status, event, err)
				}
				var te *commerce.TransitionError
				if !errors.As(err, &te) || te.From != string(status) || te.Event != string(event) {
					t.Fatalf("transition error = %#v", err)
				}
				if commerce.CanTransitionWithdrawal(status, event) {
					t.Fatalf("CanTransitionWithdrawal(%s, %s) = true", status, event)
				}
			}
		}
	}
}

func TestWithdrawalUnknownStatusOrEvent(t *testing.T) {
	if _, err := commerce.TransitionWithdrawal("bogus", commerce.WithdrawalApprove); !errors.Is(err, commerce.ErrInvalidInput) {
		t.Fatalf("unknown status error = %v; want ErrInvalidInput", err)
	}
	if _, err := commerce.TransitionWithdrawal(commerce.WithdrawalPendingReview, "bogus"); !errors.Is(err, commerce.ErrInvalidInput) {
		t.Fatalf("unknown event error = %v; want ErrInvalidInput", err)
	}
	if commerce.WithdrawalStatus("bogus").Valid() || commerce.WithdrawalEvent("bogus").Valid() {
		t.Fatal("bogus status/event reported valid")
	}
}

func TestValidateWithdrawalRequest(t *testing.T) {
	if err := commerce.ValidateWithdrawalRequest(1000, 1500, 1000); err != nil {
		t.Fatalf("valid request = %v", err)
	}
	if err := commerce.ValidateWithdrawalRequest(1500, 1500, 0); err != nil {
		t.Fatalf("full-balance request = %v", err)
	}
	cases := []struct{ amount, available, minimum commerce.Cents }{
		{0, 1500, 0}, {-100, 1500, 0}, // non-positive amount
		{100, -1, 0},       // negative available
		{100, 1500, -1},    // negative minimum
		{999, 1500, 1000},  // below minimum
		{1501, 1500, 1000}, // exceeds available
	}
	for _, tc := range cases {
		if err := commerce.ValidateWithdrawalRequest(tc.amount, tc.available, tc.minimum); !errors.Is(err, commerce.ErrInvalidInput) {
			t.Fatalf("request %+v error = %v; want ErrInvalidInput", tc, err)
		}
	}
}
