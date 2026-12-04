package dsh

import (
	"maps"
	"reflect"
	"slices"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Start keys (harness.StartKeyer): what the dsh plugin on this computer said, in its last
// desktop.config, a new session may start with (OMD's Ultra), all off. Kept by executor (DSH
// Desktop's door, the headless fallback's); a config with none, or the executor gone, drops them.

// putKeys keeps keys as executor id's; none: drops them. Whether they changed.
func (c *Channel) putKeys(id string, keys []api.Attached) bool {
	c.keyMu.Lock()
	defer c.keyMu.Unlock()
	was, had := c.keys[id]
	if len(keys) == 0 {
		delete(c.keys, id)
		return had
	}
	if c.keys == nil {
		c.keys = map[string][]api.Attached{}
	}
	now := copyKeys(keys)
	c.keys[id] = now
	return !had || !reflect.DeepEqual(was, now)
}

func (c *Channel) dropKeys(id string) {
	c.keyMu.Lock()
	delete(c.keys, id)
	c.keyMu.Unlock()
}

// StartKeys are the keys a session may start with, as last told: those of the executor a launch
// goes to, else of any other here.
func (c *Channel) StartKeys() []api.Attached {
	var host string
	if mc := c.inprocHost(); mc != nil {
		host = mc.ID()
	}
	c.keyMu.Lock()
	defer c.keyMu.Unlock()
	if k, ok := c.keys[host]; ok {
		return copyKeys(k)
	}
	for _, id := range slices.Sorted(maps.Keys(c.keys)) {
		return copyKeys(c.keys[id])
	}
	return nil
}

// DefaultPreset is the preset a session given none runs with, from the presets kept (not asked:
// "" when none are).
func (c *Channel) DefaultPreset() string {
	c.presetMu.Lock()
	defer c.presetMu.Unlock()
	if c.presets == nil {
		return ""
	}
	return c.presets.def
}

func copyKeys(keys []api.Attached) []api.Attached {
	if len(keys) == 0 {
		return nil
	}
	out := make([]api.Attached, len(keys))
	for i, k := range keys {
		k.Content = maps.Clone(k.Content)
		k.Presets = slices.Clone(k.Presets)
		out[i] = k
	}
	return out
}
