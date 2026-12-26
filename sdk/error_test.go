package sutra

import (
	"errors"
	"fmt"
	"testing"
)

func TestToAPIError(t *testing.T) {
	unwrapped := NewError("GatewayDown", "503")
	wrappedOnceInner := NewError("GatewayDown", "503")
	wrappedTwiceInner := NewError("GatewayDown", "503")
	nonRetryableInner := NewNonRetryableError("CardDeclined", "insufficient funds")

	for _, tt := range []struct {
		name             string
		err              error
		inner            *Error
		wantType         string
		wantMessage      string
		wantNonRetryable bool
		wantInnerMessage string
	}{
		{
			name:        "plain error",
			err:         errors.New("connection reset"),
			wantType:    "Error",
			wantMessage: "connection reset",
		},
		{
			name:             "unwrapped sutra error",
			err:              unwrapped,
			inner:            unwrapped,
			wantType:         "GatewayDown",
			wantMessage:      "503",
			wantInnerMessage: "503",
		},
		{
			name:             "wrapped once",
			err:              fmt.Errorf("charge order 42: %w", wrappedOnceInner),
			inner:            wrappedOnceInner,
			wantType:         "GatewayDown",
			wantMessage:      "charge order 42: GatewayDown: 503",
			wantInnerMessage: "503",
		},
		{
			name:             "wrapped twice",
			err:              fmt.Errorf("checkout: %w", fmt.Errorf("charge order 42: %w", wrappedTwiceInner)),
			inner:            wrappedTwiceInner,
			wantType:         "GatewayDown",
			wantMessage:      "checkout: charge order 42: GatewayDown: 503",
			wantInnerMessage: "503",
		},
		{
			name:             "wrapped non-retryable error",
			err:              fmt.Errorf("validate card: %w", nonRetryableInner),
			inner:            nonRetryableInner,
			wantType:         "CardDeclined",
			wantMessage:      "validate card: CardDeclined: insufficient funds",
			wantNonRetryable: true,
			wantInnerMessage: "insufficient funds",
		},
		{
			name:             "wrapped ErrCanceled",
			err:              fmt.Errorf("wait for approval: %w", ErrCanceled),
			inner:            ErrCanceled,
			wantType:         "Canceled",
			wantMessage:      "wait for approval: Canceled: canceled",
			wantInnerMessage: "canceled",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := toAPIError(tt.err)
			if got.Type != tt.wantType {
				t.Errorf("Type = %q, want %q", got.Type, tt.wantType)
			}
			if got.Message != tt.wantMessage {
				t.Errorf("Message = %q, want %q", got.Message, tt.wantMessage)
			}
			if got.NonRetryable != tt.wantNonRetryable {
				t.Errorf("NonRetryable = %v, want %v", got.NonRetryable, tt.wantNonRetryable)
			}
			if tt.inner != nil {
				if got == tt.inner {
					t.Errorf("toAPIError returned the original *Error pointer; want a copy")
				}
				if tt.inner.Message != tt.wantInnerMessage {
					t.Errorf("inner Message mutated to %q, want %q", tt.inner.Message, tt.wantInnerMessage)
				}
			}
		})
	}
}
