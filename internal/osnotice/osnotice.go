// Package osnotice shows the system's own notifications, with buttons that answer in the app:
// macOS's UserNotifications, Windows' toasts and the desktop's org.freedesktop.Notifications, each
// in pure Go, and Android's, in Kotlin (internal/phone). mygo's own have a title and a text, no buttons.
//
// Center is each system's: Open, then Show and Remove by the notification's ID. Show and Remove
// may wait on the system: not for the UI thread, and one at a time.
package osnotice

// App is who the notifications are from.
type App struct {
	ID   string // letters, digits and dots, the same in every run (a Mac's is its bundle's own)
	Name string
	Icon []byte // PNG; Windows alone has none of the app's own to show; Android's status bar takes its alpha
	Dir  string // a directory of the app's for the pictures (Windows)
	// Android's: its kinds of notifications as the system's settings list them (what waits for an
	// answer, what is told, the app kept running), and what the one of the last kind says,
	// in voice too.
	Asks, Told, Kept, KeptText, Voice string
}

// Notice is one notification.
type Notice struct {
	// ID names it: shown again, it takes the place of the one before; pressed, it is told. No
	// spaces in it.
	ID                    string
	Group                 string // the ones of a group are gathered in one stack (macOS)
	Title, Subtitle, Body string
	Face                  []byte // PNG or JPEG beside the words; nil: none
	Keys                  []Key  // its buttons, in order
	Stay                  bool   // it stays on screen till it is dealt with, where the app may say so
}

// Key is a button: its ID, told as it is pressed (letters alone), and its words. Quiet: the app
// stays where it is; else it comes forward.
type Key struct {
	ID, Label string
	Quiet     bool
}
