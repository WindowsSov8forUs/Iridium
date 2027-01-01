package osnotice

import "github.com/kumoSleeping/iridium/internal/phone"

// Center is Android's notifications, its Kotlin internal/phone's.
type Center struct{}

// Open readies them; press is told each key pressed. One pressed itself is told as mygo's own
// (App.OnNotificationClick), which also starts the app for it.
func Open(app App, press func(id, key string), _ func()) (*Center, error) {
	return &Center{}, phone.OpenNotices(phone.NoticeWords{Asks: app.Asks, Told: app.Told, Kept: app.Kept, KeptText: app.KeptText, Voice: app.Voice, Icon: app.Icon}, press)
}

// Allowed: the person lets the app notify.
func (c *Center) Allowed() bool {
	ok, err := phone.NoticesAllowed()
	return ok || err != nil
}

// Show shows n. A key that would open the app is not shown: the notification pressed does that.
func (c *Center) Show(n Notice) error {
	p := phone.Notice{ID: n.ID, Title: n.Title, Subtitle: n.Subtitle, Body: n.Body, Face: n.Face, Ask: n.Stay}
	for _, k := range n.Keys {
		if k.Quiet {
			p.Keys = append(p.Keys, phone.Key{ID: k.ID, Label: k.Label})
		}
	}
	return phone.ShowNotice(p)
}

// Remove takes the notification id away.
func (c *Center) Remove(id string) error { return phone.RemoveNotice(id) }
