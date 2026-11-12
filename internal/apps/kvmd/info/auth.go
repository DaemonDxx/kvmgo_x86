package info

import "context"

// AuthInfoSubmanager implements the "auth" info field.
type AuthInfoSubmanager struct {
	enabled  bool
	notifier *notifier
}

// NewAuth creates the auth submanager.
func NewAuth(enabled bool) *AuthInfoSubmanager {
	return &AuthInfoSubmanager{enabled: enabled, notifier: newNotifier()}
}

// GetState returns whether authentication is enabled.
func (a *AuthInfoSubmanager) GetState() any {
	return map[string]any{"enabled": a.enabled}
}

// TriggerState asks the poller to re-read the state.
func (a *AuthInfoSubmanager) TriggerState() { a.notifier.Notify() }

// PollState emits the state after each trigger.
func (a *AuthInfoSubmanager) PollState(ctx context.Context) <-chan any {
	return pollOnNotify(ctx, a.notifier, a.GetState)
}
