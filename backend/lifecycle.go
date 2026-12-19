package backend

import "context"

// Startup saves the runtime context and loads persisted servers & TCP forwards.
func (a *App) Startup(ctx context.Context) {
	a.eventMu.Lock()
	a.ctx = ctx
	a.eventMu.Unlock()
	a.startup()
}

// BeforeClose stops all TCP forwards and disconnects all tunnels on shutdown.
func (a *App) BeforeClose(ctx context.Context) bool {
	a.StopAllForwards()
	a.DisconnectAll()
	return false
}
