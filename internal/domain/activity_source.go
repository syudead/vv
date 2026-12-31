package domain

import "context"

// ActivitySource names the way an owner's change came in, empty for this app's own screens.
type ActivitySource string

// ActivitySourceAPI marks a change made with an API token, through /api/v1 or /mcp.
const ActivitySourceAPI ActivitySource = "api"

type activitySourceKey struct{}

// WithActivitySource marks the activity entries the owner's changes under ctx write.
func WithActivitySource(ctx context.Context, source ActivitySource) context.Context {
	return context.WithValue(ctx, activitySourceKey{}, source)
}

func ActivitySourceFrom(ctx context.Context) ActivitySource {
	source, _ := ctx.Value(activitySourceKey{}).(ActivitySource)
	return source
}
