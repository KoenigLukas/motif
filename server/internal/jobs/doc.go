// Package jobs holds the server's background jobs with no HTTP surface: the
// Rejoiner, the NodeReconciler, the PlaybackPresence watch, the
// authority-lapse sweep (NewPlaybackLapse), the session deadline store
// (SessionDeadlines) and the expiry sweep of pending speakers
// (PendingExpiry). internal/server builds and starts them. A job that needs
// a handler's behaviour receives it as a function; jobs never imports
// internal/httpapi (depguard).
package jobs
