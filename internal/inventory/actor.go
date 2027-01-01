package inventory

import "context"

type actorKey struct{}

// WithActor says who is making the changes that follow. Every stock movement records it.
func WithActor(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, actorKey{}, name)
}

func actor(ctx context.Context) string {
	name, _ := ctx.Value(actorKey{}).(string)
	return name
}
