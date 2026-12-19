//go:build nowails

package backend

import "context"

func emitRuntimeEvent(_ context.Context, _ string, _ ...any) {}

func openBrowserRuntime(_ context.Context, _ string) bool { return false }
