package security

import "context"

type trustKey struct{}

// WithWorkspaceTrust records the bootstrap trust decision on the context.
func WithWorkspaceTrust(ctx context.Context, isTrusted bool) context.Context {
	return context.WithValue(ctx, trustKey{}, isTrusted)
}

// IsWorkspaceTrusted reports the recorded trust decision. An absent decision
// fails closed.
func IsWorkspaceTrusted(ctx context.Context) bool {
	trusted, _ := ctx.Value(trustKey{}).(bool)
	return trusted
}
