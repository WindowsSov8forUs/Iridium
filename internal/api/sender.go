package api

import "strings"

// Sender joins an app's ID and the login of it a message came from ("<app>/<login>": its whole
// ID, docs/node.md "身份"), as a transcript's sources give it; SplitSender takes them apart.
func Sender(terminal, login string) string {
	if login == "" {
		return terminal
	}
	return terminal + "/" + login
}

// SplitSender takes a Sender apart (and leaves out a device, WithDevice's): the app, whole, and
// the login of it, after the last "/" (a login has none): "<node>/<login>" a node's person or
// agent, "<node>/<app>/<login>" a bot's login.
func SplitSender(s string) (terminal, login string) {
	s, _, _ = strings.Cut(s, deviceSep)
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

const deviceSep = "\x1f"

// WithDevice is sender with the device it was sent from (a person's browser: Device), as a
// transcript's sources give it; SenderDevice tells it.
func WithDevice(sender, device string) string {
	if device == "" {
		return sender
	}
	return sender + deviceSep + device
}

// SenderDevice is the device a sender (WithDevice) was sent from, "" if it does not say.
func SenderDevice(s string) string {
	_, d, _ := strings.Cut(s, deviceSep)
	return d
}
