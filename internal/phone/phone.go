// Package phone is what the Android app needs of the system that MyGo does not have: the pages'
// cookies, which its Cookies does not read there; the phone's model, its host name being
// localhost; going to the background, and back from the browser; notifications with keys, and
// running on out of sight to hear of them. Its Kotlin is compiled into the app by mygo build
// (mygo-plugin.json). Elsewhere each says it is not supported.
package phone

import (
	"context"
	"encoding/json"
	"time"

	"github.com/egoist/mygo"
)

// call waits for the phone's main thread, seconds busy as the app starts on a slow one.
func call(method string, args, reply any) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return mygo.Native("iridium").Call(ctx, method, args, reply)
}

// Cookies is the Cookie header the pages send url, HttpOnly ones in it; "" none.
func Cookies(url string) (string, error) {
	var r struct {
		Cookies string `json:"cookies"`
	}
	err := call("cookies", map[string]string{"url": url}, &r)
	return r.Cookies, err
}

// Model is the phone's, as its maker names it ("Pixel 9").
func Model() (string, error) {
	var r struct {
		Model string `json:"model"`
	}
	err := call("model", nil, &r)
	return r.Model, err
}

// Paper is the pages' ground ("#rrggbb"), which shows under the system's bars.
func Paper(color string) error { return call("paper", map[string]string{"color": color}, nil) }

// Ask runs js in the page in front and is what it comes to, as JSON: null with none, or one that
// does not answer.
func Ask(js string) (string, error) {
	var r struct {
		JSON string `json:"json"`
	}
	err := call("ask", map[string]string{"js": js}, &r)
	return r.JSON, err
}

// Leave puts the app in the background, as the back key does where there is nothing to go back to.
func Leave() error { return call("leave", nil, nil) }

// Browse opens url in the person's browser, over the app where the browser can (a custom tab).
func Browse(url string) error { return call("browse", map[string]string{"url": url}, nil) }

// Front puts away the browser Browse opened over the app.
func Front() error { return call("front", nil, nil) }

// Save puts a copy of the file at path in the system's Downloads.
func Save(path string) error { return call("save", map[string]string{"path": path}, nil) }

// NoticeWords are the app's kinds of notifications as the system's settings list them (Asks,
// Told, Kept), what the one that stands while the app is kept running says, and what it says in
// voice (Voice), and the picture of them all in the status bar: a PNG, its alpha alone.
type NoticeWords struct {
	Asks     string `json:"asks"`
	Told     string `json:"told"`
	Kept     string `json:"kept"`
	KeptText string `json:"keptText"`
	Voice    string `json:"voiceText"`
	Icon     []byte `json:"icon"`
}

// Notice is a notification; Ask: of the kind that waits for an answer. Face: PNG or JPEG.
type Notice struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Body     string `json:"body"`
	Face     []byte `json:"face,omitempty"`
	Ask      bool   `json:"ask"`
	Keys     []Key  `json:"keys,omitempty"`
}

// Key is a button of a Notice, which leaves the app where it is.
type Key struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// OpenNotices is before any other of the notices'; press is told each key pressed. A notification
// pressed itself is told as mygo's own (App.OnNotificationClick).
func OpenNotices(w NoticeWords, press func(id, key string)) error {
	mygo.Native("iridium").On("notice", func(data []byte) {
		var p struct{ ID, Key string }
		if json.Unmarshal(data, &p) == nil {
			go press(p.ID, p.Key)
		}
	})
	return call("noticesOpen", w, nil)
}

// NoticesAllowed: the person lets the app notify.
func NoticesAllowed() (bool, error) {
	var r struct {
		Allowed bool `json:"allowed"`
	}
	err := call("noticesAllowed", nil, &r)
	return r.Allowed, err
}

func ShowNotice(n Notice) error { return call("notice", n, nil) }

func RemoveNotice(id string) error { return call("noticeRemove", map[string]string{"id": id}, nil) }

// NoticeSettings opens the system's settings of the app's notifications.
func NoticeSettings() error { return call("noticeSettings", nil, nil) }

// Keep has the system keep the app running while it is out of sight, or no more, a notification
// saying so; the first time it asks the person for the right to notify. Not let to, or before
// OpenNotices: nothing.
func Keep(on bool) error { return call("keep", map[string]bool{"on": on}, nil) }
