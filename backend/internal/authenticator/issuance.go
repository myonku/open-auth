package authenticator

import (
	"context"

	"open-auth/internal/engine"
)

// IssuanceGate checks platform authorization separately from protocol validation.
type IssuanceGate interface {
	// CheckRefresh verifies the current platform binding of the original refresh
	// material after the engine has verified the client and checked for replay.
	CheckRefresh(ctx context.Context, originalRefreshToken string, prepared engine.PreparedExchange) error
	// FinalizeIssuance verifies the actual token response against the committed
	// engine record and current platform authority. Success means the platform
	// binding committed and the gateway may release the response.
	FinalizeIssuance(context.Context, engine.ExchangeResult) error
}
