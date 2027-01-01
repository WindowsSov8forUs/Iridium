package desktop

import "github.com/ebitengine/purego/objc"

// dropToPage leaves the files dragged onto a window to its page (main thread, before a window is
// made). mygo's surface lies over the page and asks for them; AppKit finds who takes a drag by
// who asked, not by hitTest:, which lets the pointer through, so no file could be dropped in the
// chat (kumo, 2027-01-02). The windows' own UI takes none: its surface asks for nothing.
func dropToPage() {
	objc.GetClass("MyGoSurfaceView").AddMethod(objc.RegisterName("registerForDraggedTypes:"),
		objc.NewIMP(func(objc.ID, objc.SEL, objc.ID) {}), "v@:@")
}
