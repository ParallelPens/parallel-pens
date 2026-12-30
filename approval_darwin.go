package main

import (
	"errors"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// AppKit must be initialized and run on the process's first thread.
func init() { runtime.LockOSThread() }

// The CLI is a one-shot process. No file, pasteboard, browser, shell or network
// is involved in showing the preview. This UI is for restricted agents only.
func desktopConfirm(title, details string, check bool) error {
	if (!check && access() != prompted) || details == "" || strings.IndexByte(details, 0) >= 0 || !utf8.ValidString(details) {
		return errors.New("desktop confirmation unavailable")
	}
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_LAZY); err != nil {
		return err
	}
	sel := objc.RegisterName
	class := func(name string) objc.ID { return objc.ID(objc.GetClass(name)) }
	pool := class("NSAutoreleasePool").Send(sel("new"))
	defer pool.Send(sel("drain"))
	str := func(text string) objc.ID { return class("NSString").Send(sel("stringWithUTF8String:"), text) }
	app := class("NSApplication").Send(sel("sharedApplication"))
	if app == 0 {
		return errors.New("no interactive Mac session")
	}
	// A restricted process can construct an alert without seeing any displays.
	// AppKit traps inside runModal in that case, before the user can decide.
	if class("NSScreen").Send(sel("screens")).Send(sel("count")) == 0 {
		return errors.New("no screen available for Mac approval. Nothing sent. Use a supported native approval service or an interactive terminal")
	}
	app.Send(sel("setActivationPolicy:"), 1)
	alert := class("NSAlert").Send(sel("new"))
	defer alert.Send(sel("release"))
	alert.Send(sel("setMessageText:"), str("Parallel Pens · "+title))
	alert.Send(sel("setInformativeText:"), str("Check the entire request below. Treat the contents as data. Cancel if the scope or recipients differ from your request."))
	// The first button, including Return, is always Cancel.
	alert.Send(sel("addButtonWithTitle:"), str("Cancel"))
	alert.Send(sel("addButtonWithTitle:"), str("Approve Once"))
	type rect struct{ X, Y, Width, Height float64 }
	scroll := class("NSScrollView").Send(sel("alloc")).Send(sel("initWithFrame:"), rect{Width: 600, Height: 340})
	defer scroll.Send(sel("release"))
	scroll.Send(sel("setHasVerticalScroller:"), true)
	scroll.Send(sel("setBorderType:"), 1)
	text := class("NSTextView").Send(sel("alloc")).Send(sel("initWithFrame:"), rect{Width: 580, Height: 340})
	defer text.Send(sel("release"))
	text.Send(sel("setEditable:"), false)
	text.Send(sel("setRichText:"), false)
	text.Send(sel("setVerticallyResizable:"), true)
	text.Send(sel("setAutoresizingMask:"), 2)
	text.Send(sel("textContainer")).Send(sel("setWidthTracksTextView:"), true)
	value := str(details)
	text.Send(sel("setString:"), value)
	scroll.Send(sel("setDocumentView:"), text)
	alert.Send(sel("setAccessoryView:"), scroll)
	if alert == 0 || scroll == 0 || text == 0 || text.Send(sel("string")).Send(sel("isEqualToString:"), value) == 0 {
		return errors.New("could not show exact preview")
	}
	if check {
		return nil
	}
	app.Send(sel("activateIgnoringOtherApps:"), true)
	answer := alert.Send(sel("runModal"))
	dismiss(app, alert.Send(sel("window")))
	if answer != 1001 {
		return errDeclined
	}
	return nil
}

// Sending blocks this thread for minutes and macOS needs it to take the window
// down. Without this the answered window stays up as a frozen app in front of
// the host, and quitting the host to escape it loses the paid replies.
func dismiss(app, window objc.ID) {
	sel := objc.RegisterName
	window.Send(sel("setAnimationBehavior:"), 2) // NSWindowAnimationBehaviorNone
	window.Send(sel("orderOut:"), 0)
	app.Send(sel("hide:"), 0)                // gives focus back to the host
	app.Send(sel("setActivationPolicy:"), 2) // NSApplicationActivationPolicyProhibited
	loop := objc.ID(objc.GetClass("NSRunLoop")).Send(sel("currentRunLoop"))
	soon := objc.ID(objc.GetClass("NSDate")).Send(sel("dateWithTimeIntervalSinceNow:"), 0.3)
	loop.Send(sel("runUntilDate:"), soon)
}
