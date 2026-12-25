package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const windowButton = "PENS_WINDOW_BUTTON"

type windowResult struct {
	Declined bool
	Error    string
	Windows  int
	Front    bool
}

// AppKit needs the first thread, which tests never run on. The test starts this
// binary again and the child answers from init, which does run there.
func init() {
	button := os.Getenv(windowButton)
	if button == "" {
		return
	}
	go pressWhenShown(button)
	err := desktopConfirm("TEST ONLY, nothing is sent", strings.Repeat("Synthetic request text. ", 300), false)
	out := windowResult{Declined: errors.Is(err, errDeclined), Windows: ownWindows()}
	if err != nil {
		out.Error = err.Error()
	}
	// Ask macOS. The process's own isActive is stale once its events stop.
	front, _ := exec.Command("/usr/bin/lsappinfo", "front").Output()
	info, _ := exec.Command("/usr/bin/lsappinfo", "info", "-only", "pid", strings.TrimSpace(string(front))).Output()
	out.Front = !strings.Contains(string(info), "pid") || strings.TrimSpace(string(info)) == fmt.Sprintf(`"pid"=%d`, os.Getpid())
	_ = json.NewEncoder(os.Stdout).Encode(out)
	os.Exit(0)
}

func pressWhenShown(title string) {
	sel := objc.RegisterName
	class := func(name string) objc.ID { return objc.ID(objc.GetClass(name)) }
	str := func(s string) objc.ID { return class("NSString").Send(sel("stringWithUTF8String:"), s) }
	var find func(objc.ID) objc.ID
	find = func(v objc.ID) objc.ID {
		if objc.Send[bool](v, sel("isKindOfClass:"), objc.GetClass("NSButton")) && objc.Send[string](v.Send(sel("title")), sel("UTF8String")) == title {
			return v
		}
		subs := v.Send(sel("subviews"))
		for i := range int(subs.Send(sel("count"))) {
			if b := find(subs.Send(sel("objectAtIndex:"), i)); b != 0 {
				return b
			}
		}
		return 0
	}
	for range 20 {
		time.Sleep(500 * time.Millisecond)
		if class("NSApplication") == 0 {
			continue
		}
		window := class("NSApplication").Send(sel("sharedApplication")).Send(sel("modalWindow"))
		if window == 0 {
			continue
		}
		if b := find(window.Send(sel("contentView"))); b != 0 {
			modes := class("NSArray").Send(sel("arrayWithObject:"), str("NSModalPanelRunLoopMode"))
			b.Send(sel("performSelectorOnMainThread:withObject:waitUntilDone:modes:"), sel("performClick:"), 0, false, modes)
			return
		}
	}
	os.Exit(3)
}

// Count what the window server still shows for this process.
func ownWindows() int {
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_GLOBAL|purego.RTLD_LAZY)
	if err != nil {
		return -1
	}
	var list func(option, relativeTo uint32) objc.ID
	purego.RegisterLibFunc(&list, lib, "CGWindowListCopyWindowInfo")
	sel := objc.RegisterName
	key := objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), "kCGWindowOwnerPID")
	all, count := list(1, 0), 0 // kCGWindowListOptionOnScreenOnly
	if all == 0 {
		return -1
	}
	for i := range int(all.Send(sel("count"))) {
		if int(all.Send(sel("objectAtIndex:"), i).Send(sel("objectForKey:"), key).Send(sel("intValue"))) == os.Getpid() {
			count++
		}
	}
	return count
}

// The caller blocks the UI thread for minutes after this returns, so an answered
// window that is still up looks like a frozen host. Opt-in because it opens real
// windows and takes focus for a moment.
func TestAnsweredWindowIsGone(t *testing.T) {
	if os.Getenv("PENS_WINDOW") == "" {
		t.Skip("set PENS_WINDOW=1 to open two real windows")
	}
	for button, declined := range map[string]bool{"Approve Once": false, "Cancel": true} {
		t.Run(button, func(t *testing.T) {
			cmd := exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), windowButton+"="+button, "PARALLEL_PENS_MODE=native")
			b, err := cmd.Output()
			must(t, err)
			var got windowResult
			must(t, json.Unmarshal(b, &got))
			if got.Declined != declined || (got.Error != "") != declined || got.Windows != 0 || got.Front {
				t.Fatalf("%+v", got)
			}
		})
	}
}
