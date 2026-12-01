package main

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/ibanks42/goui-kit/gk"
	"github.com/ibanks42/goui-kit/gk/kit"
	"github.com/ibanks42/goui-kit/gk/s"
)

const testCustomSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6" fill="currentColor"/></svg>`

type sysState struct {
	observedKeys    []string
	interceptedKeys []string
	listeners       []gk.ActionListener
	keptBefore      int
}

func (a *App) sysInit(cx *gk.Cx) {
	st := &sysState{keptBefore: gk.TestKeptCount()}
	a.sys = st

	// 1. Fonts API: FontNames and AddFonts (empty slice succeeds, invalid bytes errors).
	names := gk.FontNames(cx)
	emptyErr := gk.AddFonts(cx)
	badErr := gk.AddFonts(cx, []byte("not-a-valid-font"))
	fmt.Printf("app sys fonts count=%d empty_ok=%v bad_err=%v\n", len(names), emptyErr == nil, badErr != nil)

	// 2. Embedded AssetSource: register, list custom + kit fallback, and later remove.
	gk.RegisterAssets(cx, gk.Asset{Path: "custom/test-star.svg", Data: []byte(testCustomSVG)})
	customList := gk.ListAssets(cx, "custom/")
	kitIcons := gk.ListAssets(cx, "icons/")
	hasCustom := slices.Contains(customList, "custom/test-star.svg")
	fmt.Printf("app sys assets registered=%v kit_icons=%d\n", hasCustom, len(kitIcons))

	// 3. Window state & controls.
	w := gk.Window{}
	ws0 := gk.GetWindowState(cx, w)
	gk.WindowSetRemSize(cx, w, 20)
	ws1 := gk.GetWindowState(cx, w)
	gk.WindowSetRemSize(cx, w, ws0.RemSize)
	gk.WindowSetEdited(cx, w, true)
	gk.WindowSetEdited(cx, w, false)
	gk.WindowSetDocumentPath(cx, w, "/tmp/gk-doc.txt")
	gk.WindowSetDocumentPath(cx, w, "")
	gk.WindowSetBackgroundAppearance(cx, w, gk.WindowBackgroundAppearanceOpaque)
	gk.WindowBlur(cx, w)
	gk.WindowFocusNext(cx, w)
	gk.WindowFocusPrev(cx, w)
	fmt.Printf("app sys window vp=%.0fx%.0f scale=%.1f rem0=%.0f rem1=%.0f\n",
		ws0.ViewportWidth, ws0.ViewportHeight, ws0.ScaleFactor, ws0.RemSize, ws1.RemSize)

	// 4. App queries, appearance override, identity, and dock menu.
	info := gk.GetAppInfo(cx)
	primaryID, displays := gk.Displays(cx)
	gk.SetAppIdentity(cx, "com.example.gktest", "GK Test")
	gk.SetWindowAppearance(cx, gk.Some(gk.WindowAppearanceDark))
	gk.SetWindowAppearance(cx, gk.None[gk.WindowAppearance]())
	act := gk.NewAction(cx, "app::sys_dock_ping")
	gk.SetDockMenu(cx, gk.MenuAction{Name: "Ping", Action: act}, gk.MenuSeparator{})
	gk.ActivateApp(cx, false)
	fmt.Printf("app sys info scale=%.2f displays=%d primary=%d\n", info.TextScaleFactor, len(displays), primaryID)

	// 5. Extended clipboard (primary selection, image, external files).
	gk.ClipboardWritePrimary(cx, "primary-hello")
	primText, primOK := gk.ClipboardReadPrimary(cx)
	gk.ClipboardWriteImage(cx, gk.ImageBytes{Format: gk.ImageFormatPng, Bytes: iconPNG})
	imgRead, imgOK := gk.ClipboardReadImage(cx)
	imgMatch := imgOK && imgRead.Format == gk.ImageFormatPng && bytes.Equal(imgRead.Bytes, iconPNG)
	gk.ClipboardWriteFiles(cx, "/tmp/gk-a.txt", "/tmp/gk-b.txt")
	filesRead := gk.ClipboardReadFiles(cx)
	filesMatch := len(filesRead) == 2 && filesRead[0] == "/tmp/gk-a.txt" && filesRead[1] == "/tmp/gk-b.txt"
	fmt.Printf("app sys clipboard primary_ok=%v primary=%q img_ok=%v files_ok=%v\n",
		primOK, primText, imgMatch, filesMatch)

	// 6. Observers and keystroke hooks.
	st.listeners = append(st.listeners,
		gk.ObserveWindowAppearance(cx, w, func(*gk.Cx) {}),
		gk.OnSystemSleep(cx, func(*gk.Cx) {}),
		gk.OnSystemWake(cx, func(*gk.Cx) {}),
		gk.OnThermalStateChange(cx, func(*gk.Cx) {}),
		gk.OnTextScaleFactorChange(cx, func(*gk.Cx) {}),
		gk.ObserveDisplays(cx, func(*gk.Cx, gk.DisplayEvent) {}),
		gk.OnOpenURLs(cx, func(*gk.Cx, []string) {}),
		gk.OnReopen(cx, func(*gk.Cx) {}),
		gk.OnSystemNotificationResponse(cx, func(*gk.Cx, gk.SystemNotificationResponse) {}),
		gk.ObserveKeystrokes(cx, func(cx *gk.Cx, e gk.KeyEvent) {
			st.observedKeys = append(st.observedKeys, e.Key)
		}),
		gk.InterceptKeystrokes(cx, func(cx *gk.Cx, e gk.KeyEvent) {
			st.interceptedKeys = append(st.interceptedKeys, e.Key)
			if e.Key == "q" {
				gk.StopPropagation(cx)
			}
		}),
	)

	gk.After(cx, 60*ms, a.sysFinish)
	st.keptBefore = gk.TestKeptCount() - len(st.listeners)
}

func (a *App) sysFinish(cx *gk.Cx) {
	st := a.sys
	gk.RemoveAsset(cx, "custom/test-star.svg")
	afterRemove := gk.ListAssets(cx, "custom/")
	for _, l := range st.listeners {
		gk.Release(cx, l)
	}
	st.listeners = nil
	keptAfter := gk.TestKeptCount()
	fmt.Printf("app sys finish removed=%v observed=%v intercepted=%v kept_delta=%d\n",
		len(afterRemove) == 0, st.observedKeys, st.interceptedKeys, keptAfter-st.keptBefore)
}

func (a *App) sysView(cx *gk.Cx) gk.Element {
	return gk.Div(s.SizeFull, s.Flex, s.FlexCol, s.ItemsCenter, s.JustifyCenter).
		Child(gk.SVG().Path("custom/test-star.svg").W(gk.Px(24)).H(gk.Px(24))).
		Child(kit.Label("sys-platform"))
}
