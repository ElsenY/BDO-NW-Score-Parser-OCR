package ports

import "context"

// Logger is the structured logging contract used by the application core.
// zap.SugaredLogger satisfies this interface without coupling the core to Zap.
type Logger interface {
	Debugw(message string, keysAndValues ...any)
	Infow(message string, keysAndValues ...any)
	Warnw(message string, keysAndValues ...any)
	Errorw(message string, keysAndValues ...any)
}

type NopLogger struct{}

func (NopLogger) Debugw(string, ...any) {}
func (NopLogger) Infow(string, ...any)  {}
func (NopLogger) Warnw(string, ...any)  {}
func (NopLogger) Errorw(string, ...any) {}

type requestIDContextKey struct{}

func WithRequestID(ctx context.Context, requestID string) context.Context {
	return context.WithValue(ctx, requestIDContextKey{}, requestID)
}

func RequestID(ctx context.Context) string {
	requestID, _ := ctx.Value(requestIDContextKey{}).(string)
	return requestID
}
