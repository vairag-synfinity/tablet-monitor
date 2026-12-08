#!/usr/bin/env python3
"""Tablet Monitor for Ubuntu - the window app. Start / Stop buttons, pairing code box and status;
the actual work is done by tabmon.py, which this window runs in the background (--gui)."""
import os
import re
import signal
import sys

import gi

gi.require_version("Gtk", "4.0")
gi.require_version("Adw", "1")
from gi.repository import Adw, Gio, GLib, Gtk  # noqa: E402

APP_ID = "com.vairag.TabletMonitor"
HERE = os.path.dirname(os.path.abspath(__file__))
ENGINE = os.path.join(HERE, "tabmon.py")
CFG = os.path.join(GLib.get_user_config_dir(), "tabmon")


def find_icon():
    for p in (os.path.join(HERE, APP_ID + ".png"), os.path.join(HERE, "..", "icons", "tablet-monitor.png")):
        if os.path.exists(p):
            return p
    return None


def setting(name, default=""):
    try:
        with open(os.path.join(CFG, "gui_" + name)) as f:
            return f.read().strip()
    except OSError:
        return default


def set_setting(name, value):
    os.makedirs(CFG, exist_ok=True)
    with open(os.path.join(CFG, "gui_" + name), "w") as f:
        f.write(value)


class Window(Adw.ApplicationWindow):
    def __init__(self, app):
        super().__init__(application=app, title="Tablet Monitor", default_width=460, default_height=620)
        self.proc = None
        self.stdin = None
        self.how = None              # current path ("USB cable" / "Wi-Fi 192.168.x.x")
        self.backup = None
        self.quality = ""
        self.last_line = ""
        self.stopping = False
        self.quit_after_stop = False
        self.connect("close-request", self.on_close)

        tv = Adw.ToolbarView()
        tv.add_top_bar(Adw.HeaderBar())
        self.set_content(tv)
        scroller = Gtk.ScrolledWindow(hscrollbar_policy=Gtk.PolicyType.NEVER)
        tv.set_content(scroller)
        clamp = Adw.Clamp(maximum_size=420)
        scroller.set_child(clamp)
        box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=14, margin_top=12, margin_bottom=24,
                      margin_start=20, margin_end=20)
        clamp.set_child(box)

        icon = find_icon()
        img = Gtk.Image.new_from_file(icon) if icon else Gtk.Image.new_from_icon_name(APP_ID)
        img.set_pixel_size(112)
        box.append(img)
        title = Gtk.Label(label="Tablet Monitor")
        title.add_css_class("title-1")
        box.append(title)

        status_box = Gtk.Box(spacing=8, halign=Gtk.Align.CENTER)
        self.dot = Gtk.Label(label="●")
        self.status = Gtk.Label(label="Stopped")
        self.status.add_css_class("title-3")
        status_box.append(self.dot)
        status_box.append(self.status)
        box.append(status_box)
        self.detail = Gtk.Label(wrap=True, justify=Gtk.Justification.CENTER)
        self.detail.add_css_class("dim-label")
        box.append(self.detail)

        # pairing code (only while the tablet asks for it)
        self.pin_reveal = Gtk.Revealer()
        pin_box = Gtk.Box(spacing=8, halign=Gtk.Align.CENTER, margin_top=4)
        self.pin = Gtk.Entry(placeholder_text="6-digit code", max_length=6, width_chars=10,
                             input_purpose=Gtk.InputPurpose.DIGITS)
        self.pin.connect("activate", self.send_pin)
        pair = Gtk.Button(label="Pair")
        pair.add_css_class("suggested-action")
        pair.connect("clicked", self.send_pin)
        pin_box.append(self.pin)
        pin_box.append(pair)
        self.pin_reveal.set_child(pin_box)
        box.append(self.pin_reveal)

        self.button = Gtk.Button(label="Start", halign=Gtk.Align.CENTER, margin_top=6)
        self.button.add_css_class("pill")
        self.button.set_size_request(200, -1)
        self.button.connect("clicked", self.toggle)
        box.append(self.button)

        group = Adw.PreferencesGroup(margin_top=10)
        self.backup_row = Adw.SwitchRow(title="Backup link",
                                        subtitle="Keep Wi-Fi ready while on the cable (and the other way round)")
        self.backup_row.set_active(setting("backup", "1") == "1")
        self.backup_row.connect("notify::active", lambda r, _p: set_setting("backup", "1" if r.get_active() else "0"))
        group.add(self.backup_row)
        self.quality_row = Adw.ComboRow(title="Quality", subtitle="Auto: 60 fps on the cable, 30 fps on Wi-Fi")
        self.quality_row.set_model(Gtk.StringList.new(["Auto", "Smooth (60 fps)", "Battery saver (30 fps)"]))
        self.quality_row.set_selected(int(setting("quality", "0") or 0))
        self.quality_row.connect("notify::selected", lambda r, _p: set_setting("quality", str(r.get_selected())))
        group.add(self.quality_row)
        box.append(group)

        exp = Gtk.Expander(label="Details", margin_top=6)
        self.log_view = Gtk.TextView(editable=False, cursor_visible=False, monospace=True,
                                     wrap_mode=Gtk.WrapMode.WORD_CHAR)
        self.log_view.add_css_class("card")
        log_scroll = Gtk.ScrolledWindow(min_content_height=170, child=self.log_view)
        exp.set_child(log_scroll)
        box.append(exp)

        help_ = Gtk.Label(wrap=True, justify=Gtk.Justification.CENTER, margin_top=6,
                          label="Open Tablet Monitor on the tablet, then press Start.\n"
                                "Touch: tap = click · drag = drag · long-press = right-click · two fingers = scroll")
        help_.add_css_class("caption")
        help_.add_css_class("dim-label")
        box.append(help_)
        self.set_state("stopped")

    # ---- UI state ----
    def set_state(self, state, detail=None):
        self.state = state
        colors = {"stopped": None, "starting": "warning", "searching": "warning", "pairing": "accent",
                  "connected": "success", "reconnecting": "warning", "error": "error"}
        for c in ("warning", "success", "error", "accent"):
            self.dot.remove_css_class(c)
        if colors.get(state):
            self.dot.add_css_class(colors[state])
        self.dot.set_visible(state != "stopped")
        text = {"stopped": "Stopped", "starting": "Starting…", "searching": "Looking for the tablet…",
                "pairing": "Pair with the tablet", "reconnecting": "Reconnecting…", "error": "Stopped"}
        if state == "connected":
            self.status.set_label("Connected over " + (self.how or "?"))
        else:
            self.status.set_label(text[state])
        if detail is None:
            detail = {
                "stopped": "The extra screen is off.",
                "starting": "",
                "searching": "Plug in the USB cable or join the same Wi-Fi, and open Tablet Monitor on the tablet.",
                "pairing": "Type the 6-digit code shown on the tablet.",
                "reconnecting": "The extra screen stays; it comes back by itself.",
            }.get(state, "")
            if state == "connected":
                parts = []
                if self.quality:
                    parts.append(self.quality)
                parts.append("backup: " + self.backup if self.backup else "no backup link")
                detail = " · ".join(parts) + "\nDrag windows onto the tablet. Arrange it in Settings › Displays."
        self.detail.set_label(detail)
        self.detail.set_visible(bool(detail))
        self.pin_reveal.set_reveal_child(state == "pairing")
        running = self.proc is not None
        self.button.set_label("Stop" if running else "Start")
        self.button.remove_css_class("suggested-action" if running else "destructive-action")
        self.button.add_css_class("destructive-action" if running else "suggested-action")
        self.button.set_sensitive(not self.stopping)
        self.backup_row.set_sensitive(not running)
        self.quality_row.set_sensitive(not running)
        if state == "pairing":
            self.pin.grab_focus()

    def append_log(self, line):
        buf = self.log_view.get_buffer()
        buf.insert(buf.get_end_iter(), line + "\n")
        if buf.get_line_count() > 400:
            buf.delete(buf.get_start_iter(), buf.get_iter_at_line(buf.get_line_count() - 400)[1])
        self.log_view.scroll_to_mark(buf.get_insert(), 0, False, 0, 0)

    # ---- engine process ----
    def toggle(self, _b=None):
        if self.proc:
            self.stop()
        else:
            self.start()

    def start(self):
        args = [sys.executable, "-u", ENGINE, "--gui"]
        if not self.backup_row.get_active():
            args.append("--no-backup")
        q = self.quality_row.get_selected()
        if q == 1:
            args += ["--fps", "60"]
        elif q == 2:
            args += ["--fps", "30"]
        self.how, self.backup, self.quality, self.last_line = None, None, "", ""
        flags = Gio.SubprocessFlags.STDIN_PIPE | Gio.SubprocessFlags.STDOUT_PIPE | Gio.SubprocessFlags.STDERR_MERGE
        try:
            self.proc = Gio.Subprocess.new(args, flags)
        except GLib.Error as e:
            self.set_state("error", "Could not start: " + e.message)
            return
        self.stdin = self.proc.get_stdin_pipe()
        self.out = Gio.DataInputStream.new(self.proc.get_stdout_pipe())
        self.out.read_line_async(GLib.PRIORITY_DEFAULT, None, self.on_line)
        self.proc.wait_async(None, self.on_exit)
        self.append_log("--- started")
        self.set_state("starting")

    def send(self, text):
        if self.stdin:
            try:
                self.stdin.write_all((text + "\n").encode(), None)
                self.stdin.flush(None)
            except GLib.Error:
                pass

    def send_pin(self, _w=None):
        if self.state != "pairing":
            return
        code = "".join(ch for ch in self.pin.get_text() if ch.isdigit())
        if len(code) != 6:
            self.detail.set_label("The code has 6 digits.")
            return
        self.pin.set_text("")
        self.send(code)
        self.set_state("starting", "Checking the code…")

    def stop(self):
        if not self.proc or self.stopping:
            return
        self.stopping = True
        self.set_state(self.state, "Stopping… (the extra screen is removed)")
        self.send("quit")
        proc = self.proc
        GLib.timeout_add_seconds(5, lambda: (proc.send_signal(signal.SIGTERM) if self.proc is proc else None) and False)

    def on_line(self, stream, res):
        try:
            line, _n = stream.read_line_finish_utf8(res)
        except GLib.Error:
            line = None
        if line is None:
            return
        line = line.rstrip()
        if line:
            self.append_log(line)
            self.handle(re.sub(r"^\d\d:\d\d:\d\d ", "", line))
        stream.read_line_async(GLib.PRIORITY_DEFAULT, None, self.on_line)

    def handle(self, t):
        self.last_line = t
        m = re.search(r"(?:connected over|switched to) (.+)$", t)
        if m:
            self.how = m.group(1).strip()
            if self.backup and self.backup == self.how:
                self.backup = None
            self.set_state("connected")
            return
        m = re.search(r"quality: (.+)$", t)
        if m:
            self.quality = m.group(1)
            if self.state == "connected":
                self.set_state("connected")
            return
        m = re.search(r"backup link ready over (.+)$", t)
        if m:
            self.backup = m.group(1).strip()
            self.set_state("connected")
            return
        if "backup link over" in t and "lost" in t:
            self.backup = None
            if self.state == "connected":
                self.set_state("connected")
        elif t.startswith("looking for the tablet"):
            self.set_state("searching")
        elif "6-digit code" in t:
            self.set_state("pairing")
        elif t.startswith("paired with"):
            self.set_state("starting", "Paired. Starting the extra screen…")
        elif t.startswith("connection lost"):
            self.set_state("reconnecting")
        elif t.startswith("ready"):
            self.set_state("connected")

    def on_exit(self, proc, res):
        try:
            proc.wait_finish(res)
        except GLib.Error:
            pass
        ok = proc.get_if_exited() and proc.get_exit_status() == 0
        self.proc, self.stdin = None, None
        was_stopping, self.stopping = self.stopping, False
        self.append_log("--- stopped")
        if was_stopping or ok:
            self.set_state("stopped")
        else:
            msg = self.last_line or "the helper stopped"
            if "pairing" in msg or "wrong" in msg:
                msg += "\nPress Start to try again."
            self.set_state("error", msg)
        if self.quit_after_stop:
            self.get_application().quit()

    def on_close(self, _w):
        if self.proc:
            self.quit_after_stop = True
            self.set_visible(False)
            self.stop()
            return True                  # keep running until the extra screen is removed
        return False


class App(Adw.Application):
    def __init__(self):
        super().__init__(application_id=APP_ID, flags=Gio.ApplicationFlags.DEFAULT_FLAGS)
        GLib.set_application_name("Tablet Monitor")

    def do_activate(self):
        win = self.get_active_window() or Window(self)
        win.present()


if __name__ == "__main__":
    sys.exit(App().run(sys.argv))
