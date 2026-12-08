package commerce

// Withdrawal of accrued distribution commission. The tenant bears
// commissions, so payout is a tenant-side obligation; this state machine
// only governs the lifecycle, persistence and the actual transfer are
// the caller's job.
//
//	pending_review --approve--> approved --begin_payout--> paying --mark_paid--> paid
//	pending_review --reject--> rejected
//	pending_review --cancel--> cancelled
//	approved       --cancel--> cancelled
//	paying         --mark_failed--> failed --retry_payout--> paying
//	failed         --cancel--> cancelled
//
// paid, rejected and cancelled are terminal. A failed payout may be
// retried or cancelled (releasing the held commission); it may not jump
// straight to paid, so every successful payment passes through paying.
type WithdrawalStatus string

const (
	WithdrawalPendingReview WithdrawalStatus = "pending_review"
	WithdrawalApproved      WithdrawalStatus = "approved"
	WithdrawalPaying        WithdrawalStatus = "paying"
	WithdrawalPaid          WithdrawalStatus = "paid"
	WithdrawalRejected      WithdrawalStatus = "rejected"
	WithdrawalCancelled     WithdrawalStatus = "cancelled"
	WithdrawalFailed        WithdrawalStatus = "failed"
)

// Valid reports whether s is a known withdrawal status.
func (s WithdrawalStatus) Valid() bool {
	switch s {
	case WithdrawalPendingReview, WithdrawalApproved, WithdrawalPaying,
		WithdrawalPaid, WithdrawalRejected, WithdrawalCancelled, WithdrawalFailed:
		return true
	}
	return false
}

// IsTerminal reports whether no further transition is possible. Terminal
// withdrawals release or consume the held commission exactly once; the
// caller must not transition them again.
func (s WithdrawalStatus) IsTerminal() bool {
	switch s {
	case WithdrawalPaid, WithdrawalRejected, WithdrawalCancelled:
		return true
	}
	return false
}

// WithdrawalEvent is an action attempted on a withdrawal.
type WithdrawalEvent string

const (
	WithdrawalApprove     WithdrawalEvent = "approve"
	WithdrawalReject      WithdrawalEvent = "reject"
	WithdrawalCancel      WithdrawalEvent = "cancel"
	WithdrawalBeginPayout WithdrawalEvent = "begin_payout"
	WithdrawalMarkPaid    WithdrawalEvent = "mark_paid"
	WithdrawalMarkFailed  WithdrawalEvent = "mark_failed"
	WithdrawalRetryPayout WithdrawalEvent = "retry_payout"
)

// Valid reports whether e is a known withdrawal event.
func (e WithdrawalEvent) Valid() bool {
	switch e {
	case WithdrawalApprove, WithdrawalReject, WithdrawalCancel,
		WithdrawalBeginPayout, WithdrawalMarkPaid, WithdrawalMarkFailed,
		WithdrawalRetryPayout:
		return true
	}
	return false
}

var withdrawalTransitions = map[WithdrawalStatus]map[WithdrawalEvent]WithdrawalStatus{
	WithdrawalPendingReview: {
		WithdrawalApprove: WithdrawalApproved,
		WithdrawalReject:  WithdrawalRejected,
		WithdrawalCancel:  WithdrawalCancelled,
	},
	WithdrawalApproved: {
		WithdrawalBeginPayout: WithdrawalPaying,
		WithdrawalCancel:      WithdrawalCancelled,
	},
	WithdrawalPaying: {
		WithdrawalMarkPaid:   WithdrawalPaid,
		WithdrawalMarkFailed: WithdrawalFailed,
	},
	WithdrawalFailed: {
		WithdrawalRetryPayout: WithdrawalPaying,
		WithdrawalCancel:      WithdrawalCancelled,
	},
}

// TransitionWithdrawal applies event to current and returns the next
// status. Unknown statuses/events are ErrInvalidInput; known but
// disallowed combinations are ErrInvalidTransition.
func TransitionWithdrawal(current WithdrawalStatus, event WithdrawalEvent) (WithdrawalStatus, error) {
	if !current.Valid() {
		return "", invalidf("unknown withdrawal status %q", string(current))
	}
	if !event.Valid() {
		return "", invalidf("unknown withdrawal event %q", string(event))
	}
	next, ok := withdrawalTransitions[current][event]
	if !ok {
		return "", &TransitionError{From: string(current), Event: string(event)}
	}
	return next, nil
}

// CanTransitionWithdrawal reports whether the transition is allowed,
// without distinguishing why not.
func CanTransitionWithdrawal(current WithdrawalStatus, event WithdrawalEvent) bool {
	_, err := TransitionWithdrawal(current, event)
	return err == nil
}

// TransitionError describes a disallowed state-machine transition. It
// unwraps to ErrInvalidTransition for errors.Is checks.
type TransitionError struct {
	From  string
	Event string
}

func (e *TransitionError) Error() string {
	return "commerce: cannot apply " + e.Event + " from " + e.From
}

func (e *TransitionError) Unwrap() error { return ErrInvalidTransition }

// ValidateWithdrawalRequest checks a new withdrawal against the
// promoter's available (settled, unheld) commission and the tenant's
// minimum withdrawal amount. Amounts are cents in the commission's
// currency; available must not be negative.
func ValidateWithdrawalRequest(amount, available, minimum Cents) error {
	if amount <= 0 {
		return invalidf("withdrawal amount must be positive: %d", int64(amount))
	}
	if available < 0 {
		return invalidf("available commission must not be negative: %d", int64(available))
	}
	if minimum < 0 {
		return invalidf("minimum withdrawal must not be negative: %d", int64(minimum))
	}
	if amount < minimum {
		return invalidf("withdrawal amount %d below minimum %d", int64(amount), int64(minimum))
	}
	if amount > available {
		return invalidf("withdrawal amount %d exceeds available commission %d",
			int64(amount), int64(available))
	}
	return nil
}
