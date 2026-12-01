// GPUI platform, font, embedded-asset, window-control, observer, native
// notification, extended clipboard, and keychain credential bindings.

package rt

import "errors"

// ResizeEdge identifies which window edge or corner an interactive resize drags.
type ResizeEdge uint8

// Window resize edges accepted by WindowStartResize.
const (
	ResizeEdgeTop         ResizeEdge = 0
	ResizeEdgeTopRight    ResizeEdge = 1
	ResizeEdgeRight       ResizeEdge = 2
	ResizeEdgeBottomRight ResizeEdge = 3
	ResizeEdgeBottom      ResizeEdge = 4
	ResizeEdgeBottomLeft  ResizeEdge = 5
	ResizeEdgeLeft        ResizeEdge = 6
	ResizeEdgeTopLeft     ResizeEdge = 7
)

// ThermalState reports the operating system's current thermal pressure level.
type ThermalState uint8

// Thermal pressure levels returned by GetAppInfo.
const (
	ThermalNominal  ThermalState = 0
	ThermalFair     ThermalState = 1
	ThermalSerious  ThermalState = 2
	ThermalCritical ThermalState = 3
)

// WindowState holds geometry, display, focus, and appearance state for a Window.
type WindowState struct {
	X, Y, Width, Height float32
	ViewportWidth       float32
	ViewportHeight      float32
	ScaleFactor         float32
	RemSize             float32
	Active              bool
	Hovered             bool
	Maximized           bool
	Fullscreen          bool
	Appearance          WindowAppearance
	DisplayID           uint64
}

// AppInfo holds global OS appearance, text scale, thermal state, and scrollbar preferences.
type AppInfo struct {
	Appearance         WindowAppearance
	TextScaleFactor    float32
	ThermalState       ThermalState
	AutoHideScrollbars bool
}

// DisplayInfo describes one connected physical display.
type DisplayInfo struct {
	ID                  uint64
	X, Y, Width, Height float32
	UUID                string
}

// DisplayEventKind distinguishes display connect, disconnect, and property change events.
type DisplayEventKind uint8

// Display event kinds delivered to ObserveDisplays callbacks.
const (
	DisplayAdded   DisplayEventKind = 0
	DisplayRemoved DisplayEventKind = 1
	DisplayChanged DisplayEventKind = 2
)

// DisplayChanges is a bitmask of changed properties in a DisplayChanged event.
type DisplayChanges uint8

// Display change flags for DisplayEvent.Changes.
const (
	DisplayChangeBounds          DisplayChanges = 1 << 0
	DisplayChangeRefreshInterval DisplayChanges = 1 << 1
)

// DisplayEvent describes a display topology or property change.
type DisplayEvent struct {
	Kind      DisplayEventKind
	DisplayID uint64
	Changes   DisplayChanges
}

// SystemNotificationAction describes one action button on a native OS notification.
type SystemNotificationAction struct {
	ID    string
	Label string
}

// SystemNotification describes a native OS notification posted via ShowSystemNotification.
type SystemNotification struct {
	Tag     string
	Title   string
	Body    string
	Actions []SystemNotificationAction
}

// SystemNotificationResponse carries the tag and optional clicked action ID when
// the user activates a native OS notification.
type SystemNotificationResponse struct {
	Tag      string
	ActionID Option[string]
}

// CredentialsDone carries the result of ReadCredentials, WriteCredentials,
// DeleteCredentials, RegisterURLScheme, or PreventIdleSleep.
type CredentialsDone struct {
	Status   DoneStatus
	Username string
	Password []byte
	Error    string
}

// Asset pairs a logical asset path (for example "icons/logo.svg") with its raw bytes.
type Asset struct {
	Path string
	Data []byte
}

func rdCredentialsDone(r *Reader) CredentialsDone {
	st := DoneStatus(r.U8())
	user := r.Str()
	pass := r.Bytes()
	errStr := r.Str()
	return CredentialsDone{Status: st, Username: user, Password: pass, Error: errStr}
}

func init() {
	RegisterShape(ShapeKey, ShapeInfo{"func(cx *Cx, e KeyEvent)", func(h any, cx *Cx, r *Reader, ret *Tape) bool {
		f, ok := h.(func(*Cx, KeyEvent))
		if ok {
			f(cx, RdKeyEvent(r))
		}
		return ok
	}})
	RegisterShape(ShapeStrList, ShapeInfo{"func(cx *Cx, urls []string)", func(h any, cx *Cx, r *Reader, ret *Tape) bool {
		f, ok := h.(func(*Cx, []string))
		if ok {
			f(cx, RdList(r, (*Reader).Str))
		}
		return ok
	}})
	RegisterShape(ShapeSysNotify, ShapeInfo{"func(cx *Cx, resp SystemNotificationResponse)", func(h any, cx *Cx, r *Reader, ret *Tape) bool {
		f, ok := h.(func(*Cx, SystemNotificationResponse))
		if ok {
			tag := r.Str()
			act := RdOpt(r, (*Reader).Str)
			f(cx, SystemNotificationResponse{Tag: tag, ActionID: act})
		}
		return ok
	}})
	RegisterShape(ShapeDisplayEvent, ShapeInfo{"func(cx *Cx, ev DisplayEvent)", func(h any, cx *Cx, r *Reader, ret *Tape) bool {
		f, ok := h.(func(*Cx, DisplayEvent))
		if ok {
			k := DisplayEventKind(r.U8())
			id := r.U64()
			ch := DisplayChanges(r.U8())
			f(cx, DisplayEvent{Kind: k, DisplayID: id, Changes: ch})
		}
		return ok
	}})
	RegisterShape(ShapeCredentials, ShapeInfo{"func(cx *Cx, d CredentialsDone)", func(h any, cx *Cx, r *Reader, ret *Tape) bool {
		f, ok := h.(func(*Cx, CredentialsDone))
		if ok {
			f(cx, rdCredentialsDone(r))
		}
		return ok
	}})
}

// AddFonts registers one or more raw font files (TTF, OTF, etc., typically from
// go:embed) with GPUI's text system.
func AddFonts(cx *Cx, fonts ...[]byte) error {
	CheckCx(cx).Flush()
	o := NewReq(CFontsOp)
	o.U8(0)
	o.U32(uint32(len(fonts)))
	for _, f := range fonts {
		o.Bytes(f)
	}
	r := Reader{B: MustCall(*o)}
	if r.U8() != 0 {
		return errors.New(r.Str())
	}
	return nil
}

// FontNames returns the sorted list of font family names available to GPUI.
func FontNames(cx *Cx) []string {
	CheckCx(cx).Flush()
	o := NewReq(CFontsOp)
	o.U8(1)
	r := Reader{B: MustCall(*o)}
	return RdList(&r, (*Reader).Str)
}

// RegisterAssets registers in-memory embedded assets served to GPUI elements
// (such as kit.Icon, gk.SVG, and gk.Img) ahead of the built-in kit icons.
func RegisterAssets(cx *Cx, assets ...Asset) {
	CheckCx(cx).Flush()
	o := NewReq(CAssetsOp)
	o.U8(0)
	o.U32(uint32(len(assets)))
	for _, a := range assets {
		o.Str(a.Path)
		o.Bytes(a.Data)
	}
	MustCall(*o)
}

// RemoveAsset removes a previously registered in-memory asset at path.
func RemoveAsset(cx *Cx, path string) {
	CheckCx(cx).Flush()
	o := NewReq(CAssetsOp)
	o.U8(1)
	o.Str(path)
	MustCall(*o)
}

// ListAssets lists all asset paths starting with prefix from both app-registered
// embedded assets and built-in kit assets.
func ListAssets(cx *Cx, prefix string) []string {
	CheckCx(cx).Flush()
	o := NewReq(CAssetsOp)
	o.U8(2)
	o.Str(prefix)
	r := Reader{B: MustCall(*o)}
	return RdList(&r, (*Reader).Str)
}

func winOp(cx *Cx, w Window, sub uint8) *Tape {
	CheckCx(cx).Flush()
	o := NewReq(CWindowOp)
	o.U64(w.h)
	o.U8(sub)
	return o
}

// WindowResize resizes window w (or the active window if zero) to width x height pixels.
func WindowResize(cx *Cx, w Window, width, height float32) {
	o := winOp(cx, w, 0)
	o.F32(width)
	o.F32(height)
	MustCall(*o)
}

// WindowMinimize minimizes window w (or the active window if zero).
func WindowMinimize(cx *Cx, w Window) { MustCall(*winOp(cx, w, 1)) }

// WindowZoom toggles the platform zoom/maximize state of window w.
func WindowZoom(cx *Cx, w Window) { MustCall(*winOp(cx, w, 2)) }

// WindowToggleFullscreen toggles native fullscreen on window w.
func WindowToggleFullscreen(cx *Cx, w Window) { MustCall(*winOp(cx, w, 3)) }

// WindowToggleSimpleFullscreen toggles borderless fullscreen on window w.
func WindowToggleSimpleFullscreen(cx *Cx, w Window) { MustCall(*winOp(cx, w, 4)) }

// WindowStartMove starts an interactive drag-move of window w.
func WindowStartMove(cx *Cx, w Window) { MustCall(*winOp(cx, w, 5)) }

// WindowStartResize starts an interactive drag-resize from edge on window w.
func WindowStartResize(cx *Cx, w Window, edge ResizeEdge) {
	o := winOp(cx, w, 6)
	o.U8(uint8(edge))
	MustCall(*o)
}

// WindowRequestAttention bounces the dock icon or flashes the taskbar entry for window w.
func WindowRequestAttention(cx *Cx, w Window) { MustCall(*winOp(cx, w, 7)) }

// WindowSetEdited sets the document-edited indicator (macOS dirty dot) on window w.
func WindowSetEdited(cx *Cx, w Window, edited bool) {
	o := winOp(cx, w, 8)
	o.Bool(edited)
	MustCall(*o)
}

// WindowSetDocumentPath associates a file path (empty clears it) with window w.
func WindowSetDocumentPath(cx *Cx, w Window, path string) {
	o := winOp(cx, w, 9)
	putOptStr(o, path)
	MustCall(*o)
}

// WindowSetBackgroundAppearance sets the backdrop material (opaque, transparent,
// blurred, mica) of window w.
func WindowSetBackgroundAppearance(cx *Cx, w Window, mode WindowBackgroundAppearance) {
	o := winOp(cx, w, 10)
	o.U8(uint8(mode))
	MustCall(*o)
}

// WindowSetRemSize sets the root rem size in pixels for window w.
func WindowSetRemSize(cx *Cx, w Window, remPx float32) {
	o := winOp(cx, w, 11)
	o.F32(remPx)
	MustCall(*o)
}

// WindowPlaySystemBell plays the platform alert sound for window w.
func WindowPlaySystemBell(cx *Cx, w Window) { MustCall(*winOp(cx, w, 12)) }

// WindowShowCharacterPalette opens the OS emoji/character picker on window w.
func WindowShowCharacterPalette(cx *Cx, w Window) { MustCall(*winOp(cx, w, 13)) }

// WindowBlur clears keyboard focus inside window w.
func WindowBlur(cx *Cx, w Window) { MustCall(*winOp(cx, w, 14)) }

// WindowFocusNext advances keyboard focus to the next focusable element in window w.
func WindowFocusNext(cx *Cx, w Window) { MustCall(*winOp(cx, w, 15)) }

// WindowFocusPrev moves keyboard focus to the previous focusable element in window w.
func WindowFocusPrev(cx *Cx, w Window) { MustCall(*winOp(cx, w, 16)) }

// GetWindowState queries bounds, viewport, scale factor, rem size, focus,
// fullscreen/maximized state, appearance, and display ID for window w.
func GetWindowState(cx *Cx, w Window) WindowState {
	r := Reader{B: MustCall(*winOp(cx, w, 17))}
	return WindowState{
		X:              r.F32(),
		Y:              r.F32(),
		Width:          r.F32(),
		Height:         r.F32(),
		ViewportWidth:  r.F32(),
		ViewportHeight: r.F32(),
		ScaleFactor:    r.F32(),
		RemSize:        r.F32(),
		Active:         r.Bool(),
		Hovered:        r.Bool(),
		Maximized:      r.Bool(),
		Fullscreen:     r.Bool(),
		Appearance:     WindowAppearance(r.U8()),
		DisplayID:      r.U64(),
	}
}

// ObserveWindowAppearance invokes f whenever window w's OS appearance (light/dark) changes.
func ObserveWindowAppearance(cx *Cx, w Window, f func(cx *Cx)) ActionListener {
	if f == nil {
		Stop("gk.ObserveWindowAppearance needs a function")
	}
	t := CheckCx(cx)
	if Vb.Active {
		Stop("a view function may not subscribe to window appearance: call gk.ObserveWindowAppearance in init or in a handler")
	}
	t.Flush()
	slot, gen := KeepHandler(cx, f, ShapeUnit)
	o := NewReq(CWindowOp)
	o.U64(w.h)
	o.U8(18)
	o.U32(slot)
	o.U32(gen)
	r := Reader{B: MustCall(*o)}
	return ActionListener{r.U64(), slot}
}

// ActivateApp brings the application to the foreground.
func ActivateApp(cx *Cx, ignoringOtherApps bool) {
	CheckCx(cx).Flush()
	o := NewReq(CAppOp)
	o.U8(0)
	o.Bool(ignoringOtherApps)
	MustCall(*o)
}

// HideApp hides the application's windows (primarily macOS).
func HideApp(cx *Cx) {
	CheckCx(cx).Flush()
	o := NewReq(CAppOp)
	o.U8(1)
	MustCall(*o)
}

// HideOtherApps hides all other running applications (macOS).
func HideOtherApps(cx *Cx) {
	CheckCx(cx).Flush()
	o := NewReq(CAppOp)
	o.U8(2)
	MustCall(*o)
}

// UnhideOtherApps unhides all other running applications (macOS).
func UnhideOtherApps(cx *Cx) {
	CheckCx(cx).Flush()
	o := NewReq(CAppOp)
	o.U8(3)
	MustCall(*o)
}

// RevealPath highlights path in the OS file manager (Finder, Explorer, etc.).
func RevealPath(cx *Cx, path string) {
	CheckCx(cx).Flush()
	o := NewReq(CAppOp)
	o.U8(4)
	o.Str(path)
	MustCall(*o)
}

// OpenWithSystem opens path with the operating system's default application.
func OpenWithSystem(cx *Cx, path string) {
	CheckCx(cx).Flush()
	o := NewReq(CAppOp)
	o.U8(5)
	o.Str(path)
	MustCall(*o)
}

// AddRecentDocument registers path in the OS recent-documents list.
func AddRecentDocument(cx *Cx, path string) {
	CheckCx(cx).Flush()
	o := NewReq(CAppOp)
	o.U8(6)
	o.Str(path)
	MustCall(*o)
}

// SetAppIdentity sets the application's platform identifier and display name.
func SetAppIdentity(cx *Cx, identifier, name string) {
	CheckCx(cx).Flush()
	o := NewReq(CAppOp)
	o.U8(7)
	o.Str(identifier)
	o.Str(name)
	MustCall(*o)
}

// SetWindowAppearance overrides the application's window appearance, or restores
// the OS default when appearance is None.
func SetWindowAppearance(cx *Cx, appearance Option[WindowAppearance]) {
	CheckCx(cx).Flush()
	o := NewReq(CAppOp)
	o.U8(8)
	if a, ok := appearance.Get(); ok {
		o.U8(1)
		o.U8(uint8(a))
	} else {
		o.U8(0)
	}
	MustCall(*o)
}

// GetAppInfo queries global OS appearance, text scale factor, thermal state,
// and scrollbar auto-hide preference.
func GetAppInfo(cx *Cx) AppInfo {
	CheckCx(cx).Flush()
	o := NewReq(CAppOp)
	o.U8(9)
	r := Reader{B: MustCall(*o)}
	return AppInfo{
		Appearance:         WindowAppearance(r.U8()),
		TextScaleFactor:    r.F32(),
		ThermalState:       ThermalState(r.U8()),
		AutoHideScrollbars: r.Bool(),
	}
}

// Displays returns the primary display ID and the list of all connected displays.
func Displays(cx *Cx) (primaryID uint64, list []DisplayInfo) {
	CheckCx(cx).Flush()
	o := NewReq(CAppOp)
	o.U8(10)
	r := Reader{B: MustCall(*o)}
	primaryID = r.U64()
	n := int(r.U32())
	list = make([]DisplayInfo, n)
	for i := range list {
		list[i] = DisplayInfo{
			ID:     r.U64(),
			X:      r.F32(),
			Y:      r.F32(),
			Width:  r.F32(),
			Height: r.F32(),
			UUID:   r.Str(),
		}
	}
	return primaryID, list
}

// SetDockMenu installs the platform dock/taskbar menu items.
func SetDockMenu(cx *Cx, items ...MenuItem) {
	CheckCx(cx).Flush()
	o := NewReq(CAppOp)
	o.U8(11)
	putMenuItems(o, items, "dock", 0)
	MustCall(*o)
}

// PreventIdleSleep keeps the system awake while the returned ActionListener is
// held; call gk.Release on it to re-enable idle sleep. Optional f is called once
// the OS sleep assertion finishes acquiring (or fails).
func PreventIdleSleep(cx *Cx, reason string, f func(cx *Cx, d CredentialsDone)) ActionListener {
	t := CheckCx(cx)
	if Vb.Active {
		Stop("a view function may not call gk.PreventIdleSleep: call it in init or in a handler")
	}
	t.Flush()
	if f == nil {
		f = func(*Cx, CredentialsDone) {}
	}
	slot, gen := KeepHandler(cx, f, ShapeCredentials)
	o := NewReq(CAppOp)
	o.U8(12)
	o.Str(reason)
	o.U32(slot)
	o.U32(gen)
	r := Reader{B: MustCall(*o)}
	return ActionListener{r.U64(), slot}
}

// RegisterURLScheme registers a custom URL scheme (such as "myapp") with the OS.
func RegisterURLScheme(cx *Cx, scheme string, f func(cx *Cx, d CredentialsDone)) Completion {
	if f == nil {
		f = func(*Cx, CredentialsDone) {}
	}
	o, slot, gen := completionBegin(cx, CAppOp, f, ShapeCredentials)
	o.U8(13)
	o.Str(scheme)
	return completionEnd(o, slot, gen)
}

func observeOp(cx *Cx, sub uint8, f any, shape uint16, name string) ActionListener {
	if f == nil {
		Stop("gk.%s needs a function", name)
	}
	t := CheckCx(cx)
	if Vb.Active {
		Stop("a view function may not register %s: call it in init or in a handler", name)
	}
	t.Flush()
	slot, gen := KeepHandler(cx, f, shape)
	o := NewReq(CObserverOp)
	o.U8(sub)
	o.U32(slot)
	o.U32(gen)
	r := Reader{B: MustCall(*o)}
	return ActionListener{r.U64(), slot}
}

// OnSystemSleep invokes f when the system is about to sleep.
func OnSystemSleep(cx *Cx, f func(cx *Cx)) ActionListener {
	return observeOp(cx, 0, f, ShapeUnit, "OnSystemSleep")
}

// OnSystemWake invokes f when the system wakes from sleep.
func OnSystemWake(cx *Cx, f func(cx *Cx)) ActionListener {
	return observeOp(cx, 1, f, ShapeUnit, "OnSystemWake")
}

// OnThermalStateChange invokes f when OS thermal pressure changes.
func OnThermalStateChange(cx *Cx, f func(cx *Cx)) ActionListener {
	return observeOp(cx, 2, f, ShapeUnit, "OnThermalStateChange")
}

// OnTextScaleFactorChange invokes f when OS text scaling changes.
func OnTextScaleFactorChange(cx *Cx, f func(cx *Cx)) ActionListener {
	return observeOp(cx, 3, f, ShapeUnit, "OnTextScaleFactorChange")
}

// ObserveDisplays invokes f whenever displays are added, removed, or reconfigured.
func ObserveDisplays(cx *Cx, f func(cx *Cx, ev DisplayEvent)) ActionListener {
	return observeOp(cx, 4, f, ShapeDisplayEvent, "ObserveDisplays")
}

// OnOpenURLs invokes f when the OS opens URLs routed to this application.
func OnOpenURLs(cx *Cx, f func(cx *Cx, urls []string)) ActionListener {
	return observeOp(cx, 5, f, ShapeStrList, "OnOpenURLs")
}

// OnReopen invokes f when the user reactivates an already running app (for example
// clicking its macOS dock icon with no windows open).
func OnReopen(cx *Cx, f func(cx *Cx)) ActionListener {
	return observeOp(cx, 6, f, ShapeUnit, "OnReopen")
}

// ObserveKeystrokes invokes f for every keystroke dispatched in the application.
func ObserveKeystrokes(cx *Cx, f func(cx *Cx, e KeyEvent)) ActionListener {
	return observeOp(cx, 7, f, ShapeKey, "ObserveKeystrokes")
}

// InterceptKeystrokes invokes f before keystroke dispatch; calling StopPropagation
// inside f consumes the keystroke.
func InterceptKeystrokes(cx *Cx, f func(cx *Cx, e KeyEvent)) ActionListener {
	return observeOp(cx, 8, f, ShapeKey, "InterceptKeystrokes")
}

// OnSystemNotificationResponse invokes f when the user clicks a native OS
// notification or one of its action buttons.
func OnSystemNotificationResponse(cx *Cx, f func(cx *Cx, resp SystemNotificationResponse)) ActionListener {
	return observeOp(cx, 9, f, ShapeSysNotify, "OnSystemNotificationResponse")
}

// ShowSystemNotification posts a native OS notification.
func ShowSystemNotification(cx *Cx, n SystemNotification) {
	CheckCx(cx).Flush()
	o := NewReq(CNotifyOp)
	o.U8(0)
	o.Str(n.Tag)
	o.Str(n.Title)
	o.Str(n.Body)
	o.U32(uint32(len(n.Actions)))
	for _, a := range n.Actions {
		o.Str(a.ID)
		o.Str(a.Label)
	}
	MustCall(*o)
}

// DismissSystemNotification retracts a delivered or pending native OS notification by tag.
func DismissSystemNotification(cx *Cx, tag string) {
	CheckCx(cx).Flush()
	o := NewReq(CNotifyOp)
	o.U8(1)
	o.Str(tag)
	MustCall(*o)
}

// ClipboardReadPrimary reads text from the Linux primary selection clipboard.
func ClipboardReadPrimary(cx *Cx) (string, bool) {
	CheckCx(cx).Flush()
	o := NewReq(CClipboardOp)
	o.U8(0)
	r := Reader{B: MustCall(*o)}
	if r.U8() == 0 {
		return "", false
	}
	return r.Str(), true
}

// ClipboardWritePrimary writes text to the Linux primary selection clipboard.
func ClipboardWritePrimary(cx *Cx, text string) {
	CheckCx(cx).Flush()
	o := NewReq(CClipboardOp)
	o.U8(1)
	o.Str(text)
	MustCall(*o)
}

// ClipboardWriteImage writes an encoded image (PNG, JPEG, etc.) to the system clipboard.
func ClipboardWriteImage(cx *Cx, img ImageBytes) {
	CheckCx(cx).Flush()
	o := NewReq(CClipboardOp)
	o.U8(2)
	o.U16(uint16(img.Format))
	o.Bytes(img.Bytes)
	MustCall(*o)
}

// ClipboardReadImage reads an image entry from the system clipboard, if present.
func ClipboardReadImage(cx *Cx) (ImageBytes, bool) {
	CheckCx(cx).Flush()
	o := NewReq(CClipboardOp)
	o.U8(3)
	r := Reader{B: MustCall(*o)}
	if r.U8() == 0 {
		return ImageBytes{}, false
	}
	fmt := ImageFormat(r.U16())
	return ImageBytes{Format: fmt, Bytes: r.Bytes()}, true
}

// ClipboardWriteFiles writes file paths to the system clipboard.
func ClipboardWriteFiles(cx *Cx, paths ...string) {
	CheckCx(cx).Flush()
	o := NewReq(CClipboardOp)
	o.U8(4)
	o.U32(uint32(len(paths)))
	for _, p := range paths {
		o.Str(p)
	}
	MustCall(*o)
}

// ClipboardReadFiles reads file paths from the system clipboard, if present.
func ClipboardReadFiles(cx *Cx) []string {
	CheckCx(cx).Flush()
	o := NewReq(CClipboardOp)
	o.U8(5)
	r := Reader{B: MustCall(*o)}
	return RdList(&r, (*Reader).Str)
}

// ReadCredentials reads stored credentials for url from the OS keychain.
func ReadCredentials(cx *Cx, url string, f func(cx *Cx, d CredentialsDone)) Completion {
	if f == nil {
		Stop("gk.ReadCredentials needs a callback")
	}
	o, slot, gen := completionBegin(cx, CCredentialsOp, f, ShapeCredentials)
	o.U8(0)
	o.Str(url)
	return completionEnd(o, slot, gen)
}

// WriteCredentials stores username and password for url in the OS keychain.
func WriteCredentials(cx *Cx, url, username string, password []byte, f func(cx *Cx, d CredentialsDone)) Completion {
	if f == nil {
		f = func(*Cx, CredentialsDone) {}
	}
	o, slot, gen := completionBegin(cx, CCredentialsOp, f, ShapeCredentials)
	o.U8(1)
	o.Str(url)
	o.Str(username)
	o.Bytes(password)
	return completionEnd(o, slot, gen)
}

// DeleteCredentials removes stored credentials for url from the OS keychain.
func DeleteCredentials(cx *Cx, url string, f func(cx *Cx, d CredentialsDone)) Completion {
	if f == nil {
		f = func(*Cx, CredentialsDone) {}
	}
	o, slot, gen := completionBegin(cx, CCredentialsOp, f, ShapeCredentials)
	o.U8(2)
	o.Str(url)
	return completionEnd(o, slot, gen)
}
