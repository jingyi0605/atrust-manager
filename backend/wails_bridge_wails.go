//go:build !nowails

package backend

import (
	"context"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func emitRuntimeEvent(ctx context.Context, name string, data ...any) {
	if ctx != nil {
		wruntime.EventsEmit(ctx, name, data...)
	}
}

func openBrowserRuntime(ctx context.Context, rawURL string) bool {
	if ctx != nil {
		wruntime.BrowserOpenURL(ctx, rawURL)
		return true
	}
	return false
}
