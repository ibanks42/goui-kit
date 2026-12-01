//! GPUI platform, font, asset, window-control, observer, notification, extended
//! clipboard, and keychain credential call handlers (`C_FONTS_OP` through `C_CREDENTIALS_OP`).

use crate::genapi::{self, Call, HandlerRef, Wire};
use crate::ops::*;
use crate::rt::{self, GkResult, Item, err};
use crate::wire::{Put, R};
use gpui_kit::{
    ActivityGuard, AnyWindowHandle, App, ClipboardEntry, ClipboardItem, DisplayEvent,
    ExternalPaths, Image, ImageFormat, KeystrokeEvent, ResizeEdge, SystemNotification,
    SystemNotificationAction, SystemNotificationResponse, ThermalState, Window,
    WindowAppearance, WindowBackgroundAppearance, px, size,
};
use std::borrow::Cow;
use std::cell::RefCell;
use std::path::{Path, PathBuf};
use std::rc::Rc;
use std::sync::{Mutex, OnceLock};

fn kept(r: &mut R) -> HandlerRef {
    HandlerRef { view: 0, handler: r.u32(), generation: r.u32() }
}

fn opt_str<'a>(r: &'a mut R) -> Option<&'a str> {
    if r.u8() != 0 { Some(r.str()) } else { None }
}

fn appearance_code(a: WindowAppearance) -> u8 {
    match a {
        WindowAppearance::Light => 0,
        WindowAppearance::VibrantLight => 1,
        WindowAppearance::Dark => 2,
        WindowAppearance::VibrantDark => 3,
    }
}

fn thermal_code(t: ThermalState) -> u8 {
    match t {
        ThermalState::Nominal => 0,
        ThermalState::Fair => 1,
        ThermalState::Serious => 2,
        ThermalState::Critical => 3,
    }
}

fn image_format(v: u16) -> ImageFormat {
    match v {
        1 => ImageFormat::Jpeg,
        2 => ImageFormat::Webp,
        3 => ImageFormat::Gif,
        4 => ImageFormat::Svg,
        5 => ImageFormat::Bmp,
        6 => ImageFormat::Tiff,
        7 => ImageFormat::Ico,
        8 => ImageFormat::Pnm,
        _ => ImageFormat::Png,
    }
}

struct StrListPayload<'a>(&'a [String]);

impl Wire for StrListPayload<'_> {
    fn put(&self, out: &mut Vec<u8>) {
        out.put_u32(self.0.len() as u32);
        for s in self.0 {
            out.put_str(s);
        }
    }
}

struct NotifyPayload<'a>(&'a SystemNotificationResponse);

impl Wire for NotifyPayload<'_> {
    fn put(&self, out: &mut Vec<u8>) {
        out.put_str(&self.0.tag);
        match &self.0.action_id {
            Some(id) => {
                out.put_u8(1);
                out.put_str(id);
            }
            None => out.put_u8(0),
        }
    }
}

struct DisplayPayload<'a>(&'a DisplayEvent);

impl Wire for DisplayPayload<'_> {
    fn put(&self, out: &mut Vec<u8>) {
        match self.0 {
            DisplayEvent::Added(id) => {
                out.put_u8(0);
                out.put_u64(u64::from(*id));
                out.put_u8(0);
            }
            DisplayEvent::Removed(id) => {
                out.put_u8(1);
                out.put_u64(u64::from(*id));
                out.put_u8(0);
            }
            DisplayEvent::Changed { id, changes } => {
                out.put_u8(2);
                out.put_u64(u64::from(*id));
                out.put_u8(changes.bits());
            }
            _ => {
                out.put_u8(2);
                out.put_u64(0);
                out.put_u8(0);
            }
        }
    }
}

struct KeystrokePayload<'a>(&'a KeystrokeEvent);

impl Wire for KeystrokePayload<'_> {
    fn put(&self, out: &mut Vec<u8>) {
        let k = &self.0.keystroke;
        out.put_str(&k.key);
        match &k.key_char {
            Some(ch) => {
                out.put_u8(1);
                out.put_str(ch);
            }
            None => out.put_u8(0),
        }
        let m = k.modifiers;
        out.put_u8(
            m.control as u8
                | (m.alt as u8) << 1
                | (m.shift as u8) << 2
                | (m.platform as u8) << 3
                | (m.function as u8) << 4,
        );
        out.put_u8(0);
    }
}

fn cred_payload(status: u8, username: &str, password: &[u8], error: &str) -> Vec<u8> {
    let mut out = Vec::with_capacity(16 + username.len() + password.len() + error.len());
    out.put_u8(status);
    out.put_str(username);
    out.put_u32(password.len() as u32);
    out.extend_from_slice(password);
    out.put_str(error);
    out
}

fn pending_urls() -> &'static Mutex<Vec<Vec<String>>> {
    static Q: OnceLock<Mutex<Vec<Vec<String>>>> = OnceLock::new();
    Q.get_or_init(|| Mutex::new(Vec::new()))
}

thread_local! {
    static OPEN_URLS_LISTENERS: RefCell<Vec<(u64, HandlerRef)>> = const { RefCell::new(Vec::new()) };
    static REOPEN_LISTENERS: RefCell<Vec<(u64, HandlerRef)>> = const { RefCell::new(Vec::new()) };
    static NOTIFY_LISTENERS: RefCell<Vec<(u64, HandlerRef)>> = const { RefCell::new(Vec::new()) };
    static NOTIFY_INSTALLED: std::cell::Cell<bool> = const { std::cell::Cell::new(false) };
    static NEXT_LISTENER_ID: std::cell::Cell<u64> = const { std::cell::Cell::new(1) };
}

fn next_id() -> u64 {
    NEXT_LISTENER_ID.with(|c| {
        let id = c.get();
        c.set(id + 1);
        id
    })
}

struct Unlisten {
    kind: u8,
    id: u64,
}

impl Drop for Unlisten {
    fn drop(&mut self) {
        match self.kind {
            0 => OPEN_URLS_LISTENERS.with(|l| l.borrow_mut().retain(|(i, _)| *i != self.id)),
            1 => REOPEN_LISTENERS.with(|l| l.borrow_mut().retain(|(i, _)| *i != self.id)),
            2 => NOTIFY_LISTENERS.with(|l| l.borrow_mut().retain(|(i, _)| *i != self.id)),
            _ => {}
        }
    }
}

/// Buffers deep-link URLs delivered by `Application::on_open_urls` and wakes the UI thread.
pub fn handle_open_urls(urls: Vec<String>) {
    if urls.is_empty() {
        return;
    }
    pending_urls().lock().unwrap().push(urls);
    crate::wake();
}

/// Dispatches any buffered `on_open_urls` batches once a host listener is registered.
pub fn drain_open_urls(cx: &mut App) {
    let listeners: Vec<HandlerRef> = OPEN_URLS_LISTENERS.with(|l| l.borrow().iter().map(|(_, h)| *h).collect());
    if listeners.is_empty() {
        return;
    }
    let batches: Vec<Vec<String>> = {
        let mut q = pending_urls().lock().unwrap();
        std::mem::take(&mut *q)
    };
    for urls in batches {
        for h in &listeners {
            let _: () = genapi::fire_app(*h, SHAPE_STR_LIST, &StrListPayload(&urls), cx);
        }
    }
}

/// Dispatches `Application::on_reopen` callbacks to registered host listeners.
pub fn handle_reopen(cx: &mut App) {
    let listeners: Vec<HandlerRef> = REOPEN_LISTENERS.with(|l| l.borrow().iter().map(|(_, h)| *h).collect());
    for h in listeners {
        let _: () = genapi::fire_app(h, SHAPE_UNIT, &(), cx);
    }
}

/// Guard holding a pending `prevent_idle_sleep` task and its acquired `ActivityGuard`.
struct SleepGuard {
    handle: u64,
    #[allow(dead_code)]
    task: gpui_kit::Task<()>,
    #[allow(dead_code)]
    guard: Rc<RefCell<Option<ActivityGuard>>>,
}

impl Drop for SleepGuard {
    fn drop(&mut self) {
        crate::platform::unmark_live(self.handle);
    }
}

fn target_window(wh: u64, c: &Call) -> GkResult<AnyWindowHandle> {
    if wh != 0 {
        return rt::with(|s| s.window(wh));
    }
    crate::platform::request_window(c).ok_or_else(|| {
        rt::GkErr(ERR_NO_CONTEXT, "this call needs an open window".into())
    })
}

fn with_target_window<T>(
    wh: u64,
    c: &mut Call,
    f: impl FnOnce(&mut Window, &mut App) -> T,
) -> GkResult<T> {
    let any = target_window(wh, c)?;
    let window = c.window_opt();
    rt::with_window(any, window, c.cx, f)
}

/// Dispatches `C_FONTS_OP` through `C_CREDENTIALS_OP`.
pub fn call(op: u16, r: &mut R, c: &mut Call) -> Option<GkResult<()>> {
    Some(match op {
        C_FONTS_OP => fonts_op(r, c),
        C_ASSETS_OP => assets_op(r, c),
        C_WINDOW_OP => window_op(r, c),
        C_APP_OP => app_op(r, c),
        C_OBSERVER_OP => observer_op(r, c),
        C_NOTIFY_OP => notify_op(r, c),
        C_CLIPBOARD_OP => clipboard_op(r, c),
        C_CREDENTIALS_OP => credentials_op(r, c),
        _ => return None,
    })
}

fn fonts_op(r: &mut R, c: &mut Call) -> GkResult<()> {
    match r.u8() {
        0 => {
            let n = r.u32() as usize;
            let mut fonts = Vec::with_capacity(n.min(256));
            for _ in 0..n {
                let len = r.u32() as usize;
                fonts.push(Cow::Owned(r.bytes(len).to_vec()));
            }
            match c.cx.text_system().add_fonts(fonts) {
                Ok(()) => c.out.put_u8(0),
                Err(e) => {
                    c.out.put_u8(1);
                    c.out.put_str(&e.to_string());
                }
            }
            Ok(())
        }
        1 => {
            let names = c.cx.text_system().all_font_names();
            c.out.put_u32(names.len() as u32);
            for name in names {
                c.out.put_str(&name);
            }
            Ok(())
        }
        sub => err(ERR_BAD_OP, format!("unknown FONTS_OP sub-op {sub}")),
    }
}

fn assets_op(r: &mut R, c: &mut Call) -> GkResult<()> {
    match r.u8() {
        0 => {
            let n = r.u32() as usize;
            for _ in 0..n {
                let path = r.str().to_string();
                let len = r.u32() as usize;
                let data = r.bytes(len).to_vec();
                gk_meter::register_asset(path, data);
            }
            c.cx.refresh_windows();
            Ok(())
        }
        1 => {
            let path = r.str();
            gk_meter::remove_asset(path);
            c.cx.refresh_windows();
            Ok(())
        }
        2 => {
            let prefix = r.str();
            let list = gk_meter::list_assets(prefix);
            c.out.put_u32(list.len() as u32);
            for item in list {
                c.out.put_str(&item);
            }
            Ok(())
        }
        sub => err(ERR_BAD_OP, format!("unknown ASSETS_OP sub-op {sub}")),
    }
}

fn window_op(r: &mut R, c: &mut Call) -> GkResult<()> {
    let wh = r.u64();
    match r.u8() {
        0 => {
            let (w, h) = (r.f32(), r.f32());
            with_target_window(wh, c, |window, _| window.resize(size(px(w), px(h))))
        }
        1 => with_target_window(wh, c, |window, _| window.minimize_window()),
        2 => with_target_window(wh, c, |window, _| window.zoom_window()),
        3 => with_target_window(wh, c, |window, _| window.toggle_fullscreen()),
        4 => with_target_window(wh, c, |window, _| window.toggle_simple_fullscreen()),
        5 => with_target_window(wh, c, |window, _| window.start_window_move()),
        6 => {
            let edge = match r.u8() {
                0 => ResizeEdge::Top,
                1 => ResizeEdge::TopRight,
                2 => ResizeEdge::Right,
                3 => ResizeEdge::BottomRight,
                4 => ResizeEdge::Bottom,
                5 => ResizeEdge::BottomLeft,
                6 => ResizeEdge::Left,
                7 => ResizeEdge::TopLeft,
                v => return err(ERR_BAD_ENUM, format!("resize edge {v}: 0..=7")),
            };
            with_target_window(wh, c, |window, _| window.start_window_resize(edge))
        }
        7 => with_target_window(wh, c, |window, _| window.request_attention()),
        8 => {
            let edited = r.u8() != 0;
            with_target_window(wh, c, |window, _| window.set_window_edited(edited))
        }
        9 => {
            let path = opt_str(r).map(PathBuf::from);
            with_target_window(wh, c, |window, _| window.set_document_path(path.as_deref()))
        }
        10 => {
            let mode = match r.u8() {
                0 => WindowBackgroundAppearance::Opaque,
                1 => WindowBackgroundAppearance::Transparent,
                2 => WindowBackgroundAppearance::Blurred,
                3 => WindowBackgroundAppearance::MicaBackdrop,
                4 => WindowBackgroundAppearance::MicaAltBackdrop,
                v => return err(ERR_BAD_ENUM, format!("window background appearance {v}: 0..=4")),
            };
            with_target_window(wh, c, |window, _| window.set_background_appearance(mode))
        }
        11 => {
            let rem = r.f32();
            with_target_window(wh, c, |window, _| window.set_rem_size(px(rem)))
        }
        12 => with_target_window(wh, c, |window, _| window.play_system_bell()),
        13 => with_target_window(wh, c, |window, _| window.show_character_palette()),
        14 => with_target_window(wh, c, |window, cx| window.blur(cx)),
        15 => with_target_window(wh, c, |window, cx| window.focus_next(cx)),
        16 => with_target_window(wh, c, |window, cx| window.focus_prev(cx)),
        17 => {
            let data = with_target_window(wh, c, |window, cx| {
                let b = window.bounds();
                let vp = window.viewport_size();
                let scale = window.scale_factor();
                let rem: f32 = window.rem_size().into();
                let active = window.is_window_active();
                let hovered = window.is_window_hovered();
                let maximized = window.is_maximized();
                let fullscreen = window.is_fullscreen();
                let appearance = appearance_code(window.appearance());
                let display_id = window.display(cx).map(|d| u64::from(d.id())).unwrap_or(0);
                (
                    f32::from(b.origin.x),
                    f32::from(b.origin.y),
                    f32::from(b.size.width),
                    f32::from(b.size.height),
                    f32::from(vp.width),
                    f32::from(vp.height),
                    scale,
                    rem,
                    active,
                    hovered,
                    maximized,
                    fullscreen,
                    appearance,
                    display_id,
                )
            })?;
            c.out.put_f32(data.0);
            c.out.put_f32(data.1);
            c.out.put_f32(data.2);
            c.out.put_f32(data.3);
            c.out.put_f32(data.4);
            c.out.put_f32(data.5);
            c.out.put_f32(data.6);
            c.out.put_f32(data.7);
            c.out.put_u8(data.8 as u8);
            c.out.put_u8(data.9 as u8);
            c.out.put_u8(data.10 as u8);
            c.out.put_u8(data.11 as u8);
            c.out.put_u8(data.12);
            c.out.put_u64(data.13);
            Ok(())
        }
        18 => {
            let h = kept(r);
            let sub = with_target_window(wh, c, |window, _| {
                window.observe_window_appearance(move |window, cx| {
                    let _: () = genapi::fire(h, SHAPE_UNIT, &(), window, cx);
                })
            })?;
            let id = rt::with(|s| s.insert(HK_SUB, Item::Sub(sub)));
            c.out.put_u64(id);
            Ok(())
        }
        sub => err(ERR_BAD_OP, format!("unknown WINDOW_OP sub-op {sub}")),
    }
}

fn app_op(r: &mut R, c: &mut Call) -> GkResult<()> {
    match r.u8() {
        0 => {
            let ignoring = r.u8() != 0;
            c.cx.activate(ignoring);
            Ok(())
        }
        1 => {
            c.cx.hide();
            Ok(())
        }
        2 => {
            c.cx.hide_other_apps();
            Ok(())
        }
        3 => {
            c.cx.unhide_other_apps();
            Ok(())
        }
        4 => {
            let p = r.str();
            c.cx.reveal_path(Path::new(p));
            Ok(())
        }
        5 => {
            let p = r.str();
            c.cx.open_with_system(Path::new(p));
            Ok(())
        }
        6 => {
            let p = r.str();
            c.cx.add_recent_document(Path::new(p));
            Ok(())
        }
        7 => {
            let id = r.str().to_string();
            let name = r.str().to_string();
            c.cx.set_app_identity(&id, &name);
            Ok(())
        }
        8 => {
            let app = if r.u8() != 0 {
                Some(match r.u8() {
                    0 => WindowAppearance::Light,
                    1 => WindowAppearance::VibrantLight,
                    2 => WindowAppearance::Dark,
                    3 => WindowAppearance::VibrantDark,
                    v => return err(ERR_BAD_ENUM, format!("window appearance {v}: 0..=3")),
                })
            } else {
                None
            };
            c.cx.set_window_appearance(app);
            Ok(())
        }
        9 => {
            c.out.put_u8(appearance_code(c.cx.window_appearance()));
            c.out.put_f32(c.cx.text_scale_factor());
            c.out.put_u8(thermal_code(c.cx.thermal_state()));
            c.out.put_u8(c.cx.should_auto_hide_scrollbars() as u8);
            Ok(())
        }
        10 => {
            let primary = c.cx.primary_display().map(|d| u64::from(d.id())).unwrap_or(0);
            let displays = c.cx.displays();
            c.out.put_u64(primary);
            c.out.put_u32(displays.len() as u32);
            for d in displays {
                let b = d.bounds();
                c.out.put_u64(u64::from(d.id()));
                c.out.put_f32(f32::from(b.origin.x));
                c.out.put_f32(f32::from(b.origin.y));
                c.out.put_f32(f32::from(b.size.width));
                c.out.put_f32(f32::from(b.size.height));
                let uuid = d.uuid().map(|u| u.to_string()).unwrap_or_default();
                c.out.put_str(&uuid);
            }
            Ok(())
        }
        11 => {
            let items = crate::platform::menu_items(r)?;
            c.cx.set_dock_menu(items);
            Ok(())
        }
        12 => {
            let reason = r.str().to_string();
            let h = kept(r);
            let rx = c.cx.prevent_idle_sleep(&reason);
            let slot: Rc<RefCell<Option<ActivityGuard>>> = Rc::new(RefCell::new(None));
            let slot_fill = slot.clone();
            let handle = rt::with(|s| s.reserve(HK_TASK));
            crate::platform::mark_live(handle);
            let window = crate::platform::request_window(c);
            let task = c.cx.spawn(async move |cx| {
                let res = rx.await;
                let payload = match res {
                    Ok(guard) => {
                        *slot_fill.borrow_mut() = Some(guard);
                        cred_payload(0, "", &[], "")
                    }
                    Err(e) => cred_payload(2, "", &[], &e.to_string()),
                };
                cx.update(|cx| {
                    cx.defer(move |cx| {
                        crate::platform::deliver(handle, h, SHAPE_CREDENTIALS, &payload, window, cx)
                    })
                });
            });
            rt::with(|s| s.put(handle, Item::Guard(Box::new(SleepGuard { handle, task, guard: slot }))));
            c.out.put_u64(handle);
            Ok(())
        }
        13 => {
            let scheme = r.str().to_string();
            let h = kept(r);
            let rx = c.cx.register_url_scheme(&scheme);
            let handle = crate::platform::spawn_completion(
                async move {
                    match rx.await {
                        Ok(()) => cred_payload(0, "", &[], ""),
                        Err(e) => cred_payload(2, "", &[], &e.to_string()),
                    }
                },
                SHAPE_CREDENTIALS,
                h,
                c,
            );
            c.out.put_u64(handle);
            Ok(())
        }
        sub => err(ERR_BAD_OP, format!("unknown APP_OP sub-op {sub}")),
    }
}

fn observer_op(r: &mut R, c: &mut Call) -> GkResult<()> {
    let sub_kind = r.u8();
    let h = kept(r);
    let handle = match sub_kind {
        0 => {
            let s = c.cx.on_system_sleep(move |cx| {
                let _: () = genapi::fire_app(h, SHAPE_UNIT, &(), cx);
            });
            rt::with(|st| st.insert(HK_SUB, Item::Sub(s)))
        }
        1 => {
            let s = c.cx.on_system_wake(move |cx| {
                let _: () = genapi::fire_app(h, SHAPE_UNIT, &(), cx);
            });
            rt::with(|st| st.insert(HK_SUB, Item::Sub(s)))
        }
        2 => {
            let s = c.cx.on_thermal_state_change(move |cx| {
                let _: () = genapi::fire_app(h, SHAPE_UNIT, &(), cx);
            });
            rt::with(|st| st.insert(HK_SUB, Item::Sub(s)))
        }
        3 => {
            let s = c.cx.on_text_scale_factor_change(move |cx| {
                let _: () = genapi::fire_app(h, SHAPE_UNIT, &(), cx);
            });
            rt::with(|st| st.insert(HK_SUB, Item::Sub(s)))
        }
        4 => {
            let s = c.cx.observe_displays(move |ev, cx| {
                let _: () = genapi::fire_app(h, SHAPE_DISPLAY_EVENT, &DisplayPayload(&ev), cx);
            });
            rt::with(|st| st.insert(HK_SUB, Item::Sub(s)))
        }
        5 => {
            let id = next_id();
            OPEN_URLS_LISTENERS.with(|l| l.borrow_mut().push((id, h)));
            let guard = rt::with(|st| st.insert(HK_SUB, Item::Guard(Box::new(Unlisten { kind: 0, id }))));
            c.cx.defer(|cx| drain_open_urls(cx));
            guard
        }
        6 => {
            let id = next_id();
            REOPEN_LISTENERS.with(|l| l.borrow_mut().push((id, h)));
            rt::with(|st| st.insert(HK_SUB, Item::Guard(Box::new(Unlisten { kind: 1, id }))))
        }
        7 => {
            let s = c.cx.observe_keystrokes(move |ev, window, cx| {
                let _: () = genapi::fire(h, SHAPE_KEY, &KeystrokePayload(ev), window, cx);
            });
            rt::with(|st| st.insert(HK_SUB, Item::Sub(s)))
        }
        8 => {
            let s = c.cx.intercept_keystrokes(move |ev, window, cx| {
                let _: () = genapi::fire(h, SHAPE_KEY, &KeystrokePayload(ev), window, cx);
            });
            rt::with(|st| st.insert(HK_SUB, Item::Sub(s)))
        }
        9 => {
            let id = next_id();
            NOTIFY_LISTENERS.with(|l| l.borrow_mut().push((id, h)));
            if !NOTIFY_INSTALLED.with(|c| c.replace(true)) {
                c.cx.on_system_notification_response(|resp, cx| {
                    let list: Vec<HandlerRef> =
                        NOTIFY_LISTENERS.with(|l| l.borrow().iter().map(|(_, h)| *h).collect());
                    for h in list {
                        let _: () = genapi::fire_app(h, SHAPE_SYS_NOTIFY, &NotifyPayload(&resp), cx);
                    }
                });
            }
            rt::with(|st| st.insert(HK_SUB, Item::Guard(Box::new(Unlisten { kind: 2, id }))))
        }
        sub => return err(ERR_BAD_OP, format!("unknown OBSERVER_OP sub-op {sub}")),
    };
    c.out.put_u64(handle);
    Ok(())
}

fn notify_op(r: &mut R, c: &mut Call) -> GkResult<()> {
    match r.u8() {
        0 => {
            let tag = r.str().to_string();
            let title = r.str().to_string();
            let body = r.str().to_string();
            let n = r.u32() as usize;
            let mut actions = Vec::with_capacity(n.min(16));
            for _ in 0..n {
                let id = r.str().to_string();
                let label = r.str().to_string();
                actions.push(SystemNotificationAction { id: id.into(), label: label.into() });
            }
            c.cx.show_system_notification(SystemNotification {
                tag: tag.into(),
                title: title.into(),
                body: body.into(),
                actions,
            });
            Ok(())
        }
        1 => {
            let tag = r.str();
            c.cx.dismiss_system_notification(tag).detach();
            Ok(())
        }
        sub => err(ERR_BAD_OP, format!("unknown NOTIFY_OP sub-op {sub}")),
    }
}

fn clipboard_op(r: &mut R, c: &mut Call) -> GkResult<()> {
    match r.u8() {
        0 => {
            #[cfg(any(target_os = "linux", target_os = "freebsd"))]
            {
                match c.cx.read_from_primary().and_then(|item| item.text()) {
                    Some(t) => {
                        c.out.put_u8(1);
                        c.out.put_str(&t);
                    }
                    None => c.out.put_u8(0),
                }
            }
            #[cfg(not(any(target_os = "linux", target_os = "freebsd")))]
            {
                c.out.put_u8(0);
            }
            Ok(())
        }
        1 => {
            let t = r.str().to_string();
            #[cfg(any(target_os = "linux", target_os = "freebsd"))]
            c.cx.write_to_primary(ClipboardItem::new_string(t));
            #[cfg(not(any(target_os = "linux", target_os = "freebsd")))]
            let _ = t;
            Ok(())
        }
        2 => {
            let fmt = image_format(r.u16());
            let len = r.u32() as usize;
            let bytes = r.bytes(len).to_vec();
            let img = Image::from_bytes(fmt, bytes);
            c.cx.write_to_clipboard(ClipboardItem::new_image(&img));
            Ok(())
        }
        3 => {
            let found = c.cx.read_from_clipboard().and_then(|item| {
                item.entries.into_iter().find_map(|e| match e {
                    ClipboardEntry::Image(img) => Some(img),
                    _ => None,
                })
            });
            match found {
                Some(img) => {
                    c.out.put_u8(1);
                    img.format.put(c.out);
                    c.out.put_u32(img.bytes.len() as u32);
                    c.out.extend_from_slice(&img.bytes);
                }
                None => c.out.put_u8(0),
            }
            Ok(())
        }
        4 => {
            let n = r.u32() as usize;
            let mut paths = Vec::with_capacity(n.min(4096));
            for _ in 0..n {
                paths.push(PathBuf::from(r.str()));
            }
            c.cx.write_to_clipboard(ClipboardItem {
                entries: vec![ClipboardEntry::ExternalPaths(ExternalPaths(paths.into()))],
            });
            Ok(())
        }
        5 => {
            let paths: Vec<String> = c
                .cx
                .read_from_clipboard()
                .map(|item| {
                    item.entries
                        .into_iter()
                        .filter_map(|e| match e {
                            ClipboardEntry::ExternalPaths(p) => Some(p),
                            _ => None,
                        })
                        .flat_map(|p| p.paths().iter().map(|pb| pb.to_string_lossy().into_owned()).collect::<Vec<_>>())
                        .collect()
                })
                .unwrap_or_default();
            c.out.put_u32(paths.len() as u32);
            for p in paths {
                c.out.put_str(&p);
            }
            Ok(())
        }
        sub => err(ERR_BAD_OP, format!("unknown CLIPBOARD_OP sub-op {sub}")),
    }
}

fn credentials_op(r: &mut R, c: &mut Call) -> GkResult<()> {
    let sub = r.u8();
    match sub {
        0 => {
            let url = r.str().to_string();
            let h = kept(r);
            let rx = c.cx.read_credentials(&url);
            let handle = crate::platform::spawn_completion(
                async move {
                    match rx.await {
                        Ok(Some((user, pass))) => cred_payload(0, &user, &pass, ""),
                        Ok(None) => cred_payload(1, "", &[], ""),
                        Err(e) => cred_payload(2, "", &[], &e.to_string()),
                    }
                },
                SHAPE_CREDENTIALS,
                h,
                c,
            );
            c.out.put_u64(handle);
            Ok(())
        }
        1 => {
            let url = r.str().to_string();
            let user = r.str().to_string();
            let len = r.u32() as usize;
            let pass = r.bytes(len).to_vec();
            let h = kept(r);
            let rx = c.cx.write_credentials(&url, &user, &pass);
            let handle = crate::platform::spawn_completion(
                async move {
                    match rx.await {
                        Ok(()) => cred_payload(0, "", &[], ""),
                        Err(e) => cred_payload(2, "", &[], &e.to_string()),
                    }
                },
                SHAPE_CREDENTIALS,
                h,
                c,
            );
            c.out.put_u64(handle);
            Ok(())
        }
        2 => {
            let url = r.str().to_string();
            let h = kept(r);
            let rx = c.cx.delete_credentials(&url);
            let handle = crate::platform::spawn_completion(
                async move {
                    match rx.await {
                        Ok(()) => cred_payload(0, "", &[], ""),
                        Err(e) => cred_payload(2, "", &[], &e.to_string()),
                    }
                },
                SHAPE_CREDENTIALS,
                h,
                c,
            );
            c.out.put_u64(handle);
            Ok(())
        }
        sub => err(ERR_BAD_OP, format!("unknown CREDENTIALS_OP sub-op {sub}")),
    }
}
