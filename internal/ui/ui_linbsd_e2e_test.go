// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

//go:build (freebsd || (linux && !android) || netbsd || openbsd) && !nintendosdk && !playstation5 && e2e

package ui

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/shape"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"

	"github.com/hajimehoshi/ebiten/v2/internal/glfw"
)

func TestWindowSizeIgnoresWrappedX11Size(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	startXvfb(t)

	// A standalone UserInterface leaves theUI for TestInitWithoutDisplay, and
	// terminating GLFW lets that test initialize it again without a display.
	u := &UserInterface{}
	if err := u.init(); err != nil {
		t.Fatalf("init: %v", err)
	}
	t.Cleanup(func() { _ = glfw.Terminate() })
	u.setRunning(true)
	if err := u.createWindow(); err != nil {
		t.Fatalf("createWindow: %v", err)
	}
	if err := u.registerWindowFramebufferSizeCallback(); err != nil {
		t.Fatalf("registerWindowFramebufferSizeCallback: %v", err)
	}

	wantW, wantH, err := u.outsideSize()
	if err != nil {
		t.Fatalf("outsideSize: %v", err)
	}

	// A window manager that computes a negative client size, such as -8x-39
	// for an output that collapsed to nothing, sends it through
	// ConfigureWindow's unsigned 16-bit fields.
	resizeWindow(t, u, 65528, 65497)
	if w, h, err := u.window.GetSize(); err != nil || w != 65528 || h != 65497 {
		t.Fatalf("X server reports %dx%d (err %v), want the wrapped 65528x65497", w, h, err)
	}

	if w, h, err := u.outsideSize(); err != nil || w != wantW || h != wantH {
		t.Errorf("outsideSize() = %v, %v, %v; want the last valid size %v, %v, nil", w, h, err, wantW, wantH)
	}
	// The window size the API reports, and the fallback outsideSize uses.
	if w, h := u.origWindowWidthInDIP, u.origWindowHeightInDIP; float64(w) != wantW || float64(h) != wantH {
		t.Errorf("origWindowSizeInDIP = %d, %d; want the last valid size %v, %v", w, h, wantW, wantH)
	}

	resizeWindow(t, u, 800, 600)
	m, ok, err := u.currentMonitor()
	if err != nil || !ok {
		t.Fatalf("currentMonitor() = %v, %v, %v", m, ok, err)
	}
	s := m.DeviceScaleFactor()
	wantW, wantH = dipFromGLFWPixel(800, s), dipFromGLFWPixel(600, s)
	if w, h, err := u.outsideSize(); err != nil || w != wantW || h != wantH {
		t.Errorf("outsideSize() after a valid resize = %v, %v, %v; want %v, %v, nil", w, h, err, wantW, wantH)
	}
}

func TestCursorOutside(t *testing.T) {
	desktops := []struct {
		name  string
		start func(t *testing.T) *desktop
	}{
		{name: "no window manager", start: func(t *testing.T) *desktop {
			return startXvfbDesktop(t)
		}},
		{name: "twm", start: func(t *testing.T) *desktop {
			// twm waits for the user to place each new window unless told
			// otherwise. In a UTF-8 locale it exits if a font it names is
			// missing, and its default, variable, comes with a package that
			// X servers only recommend, unlike fixed, which they build in.
			config := `RandomPlacement
TitleFont "fixed"
ResizeFont "fixed"
MenuFont "fixed"
IconFont "fixed"
IconManagerFont "fixed"
`
			rc := filepath.Join(t.TempDir(), "twmrc")
			if err := os.WriteFile(rc, []byte(config), 0o644); err != nil {
				t.Fatal(err)
			}
			return startXvfbDesktop(t, "twm", "-f", rc)
		}},
		{name: "openbox", start: func(t *testing.T) *desktop {
			return startXvfbDesktop(t, "openbox", "--sm-disable")
		}},
		{name: "Xwayland", start: startSwayDesktop},
	}
	for _, dt := range desktops {
		t.Run(dt.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()

			d := dt.start(t)

			u := &UserInterface{}
			if err := u.init(); err != nil {
				t.Fatalf("init: %v", err)
			}
			t.Cleanup(func() { _ = glfw.Terminate() })
			u.setRunning(true)
			if err := u.createWindow(); err != nil {
				t.Fatalf("createWindow: %v", err)
			}
			d.place(t, u, image.Pt(200, 150))
			origin := settledWindowPosition(t, u)
			width, height, err := u.window.GetSize()
			if err != nil {
				t.Fatalf("GetSize: %v", err)
			}
			// With the screen as large as the window, cursor positions are
			// in the window's own coordinates.
			u.context = &context{
				screenWidth: float64(width), screenHeight: float64(height),
				offscreenWidth: float64(width), offscreenHeight: float64(height),
			}

			xw, err := u.window.GetX11Window()
			if err != nil {
				t.Fatalf("GetX11Window: %v", err)
			}
			// Where a window manager or a compositor draws a title bar,
			// right above the window; the same spot is bare without one.
			above := -10
			frameTop, framed := windowFrameTop(t, d.conn, d.root, xproto.Window(xw))
			if framed != d.reparents {
				t.Fatalf("window reparented into a frame = %v; want %v", framed, d.reparents)
			}
			if framed {
				titleBar := origin.Y - frameTop
				if titleBar < 4 {
					t.Fatalf("the frame starts %d pixels above the window; want a title bar", titleBar)
				}
				above = -titleBar / 2
			}

			// cursorIs waits for the cursor to be reported outside the
			// window or not, at a position if at is not nil, and with the
			// left button pressed or not. Window managers and compositors
			// act on windows and pass input on asynchronously.
			cursorIs := func(outside bool, at *image.Point, pressed bool) bool {
				deadline := time.Now().Add(2 * time.Second)
				for {
					if err := glfw.PollEvents(); err != nil {
						t.Fatalf("PollEvents: %v", err)
					}
					if err := u.updateInputStateImpl(); err != nil {
						t.Fatalf("updateInputStateImpl: %v", err)
					}
					s := &u.inputState
					if s.CursorOutside == outside && s.MouseButtonPressed[MouseButton0] == pressed &&
						(at == nil || (s.CursorX == float64(at.X) && s.CursorY == float64(at.Y))) {
						return true
					}
					if time.Now().After(deadline) {
						return false
					}
					time.Sleep(5 * time.Millisecond)
				}
			}

			other := image.Rect(50, 50, 250, 250)
			// A position on the window that other does not cover and no
			// case below uses.
			onWindow := image.Pt(400, 300)
			tests := []struct {
				name string
				// at is the cursor position relative to the window.
				at image.Point
				// otherWindow is the window another client maps above the
				// window, over other, if any.
				otherWindow otherWindow
				// otherCloses closes the other window once the cursor is
				// under it. The X server tells at once what the cursor is
				// on then; a Wayland compositor may only tell its X server
				// once the cursor moves, as sway 1.11 does.
				otherCloses bool
				// hidden hides the window, for good.
				hidden bool
				// drag moves the cursor to at with the left button held
				// since it was on the window.
				drag    bool
				outside bool
			}{
				{name: "on the window", at: image.Pt(100, 100)},
				{name: "on the window's first pixel", at: image.Pt(0, 0)},
				{name: "on the window's last pixel", at: image.Pt(width-1, height-1)},
				{name: "past the window's right edge", at: image.Pt(width, height-1), outside: true},
				{name: "past the window's bottom edge", at: image.Pt(width-1, height), outside: true},
				{name: "left of the window", at: image.Pt(-1, 100), outside: true},
				{name: "above the window", at: image.Pt(100, above), outside: true},
				{name: "far from the window", at: image.Pt(-150, -100), outside: true},
				{name: "dragged across the window", at: image.Pt(100, 100), drag: true},
				{name: "dragged past the window's right edge", at: image.Pt(width+20, 100), drag: true, outside: true},
				{name: "dragged above the window", at: image.Pt(100, above), drag: true, outside: true},
				{name: "under another client's window", at: image.Pt(100, 100), otherWindow: xWindow, outside: true},
				{name: "on the last pixel under another client's window", at: image.Pt(249, 249), otherWindow: xWindow, outside: true},
				{name: "beside another client's window", at: image.Pt(250, 250), otherWindow: xWindow},
				{name: "under a window that takes no input", at: image.Pt(100, 100), otherWindow: xWindowNoInput},
				{name: "where another client's window was", at: image.Pt(100, 100), otherWindow: xWindow, otherCloses: true},
				{name: "under a Wayland client's window", at: image.Pt(100, 100), otherWindow: waylandWindow, outside: true},
				{name: "on the last pixel under a Wayland client's window", at: image.Pt(249, 249), otherWindow: waylandWindow, outside: true},
				{name: "beside a Wayland client's window", at: image.Pt(250, 250), otherWindow: waylandWindow},
				{name: "where a Wayland client's window was", at: image.Pt(100, 100), otherWindow: waylandWindow, otherCloses: true},
				// Last, as a window manager places a window anew when it
				// shows again.
				{name: "where the hidden window was", at: image.Pt(100, 100), hidden: true, outside: true},
			}
			for _, tt := range tests {
				if tt.otherWindow == waylandWindow && d.mapWaylandWindow == nil {
					continue
				}
				t.Run(tt.name, func(t *testing.T) {
					// Every case starts from the window, so that a cursor
					// still reported there shows.
					d.warp(t, onWindow.Add(origin))
					if !cursorIs(false, &onWindow, false) {
						t.Fatalf("CursorOutside = %v at %v, %v; want the cursor on the window at %v to begin with",
							u.inputState.CursorOutside, u.inputState.CursorX, u.inputState.CursorY, onWindow)
					}

					closeOther := func() {}
					switch tt.otherWindow {
					case xWindow, xWindowNoInput:
						w := mapWindowAbove(t, d.conn, d.root, other.Add(origin), tt.otherWindow == xWindowNoInput)
						closeOther = func() {
							if err := xproto.DestroyWindowChecked(d.conn, w).Check(); err != nil {
								t.Errorf("DestroyWindow: %v", err)
							}
						}
					case waylandWindow:
						closeOther = d.mapWaylandWindow(t, other.Add(origin))
					}
					defer func() { closeOther() }()
					if tt.hidden {
						if err := u.window.Hide(); err != nil {
							t.Fatalf("Hide: %v", err)
						}
					}

					if tt.drag {
						d.button(t, true)
						defer d.button(t, false)
					}
					d.warp(t, tt.at.Add(origin))
					if tt.otherCloses {
						if !cursorIs(true, nil, false) {
							t.Fatal("CursorOutside = false under the other window; want true")
						}
						closeOther()
						closeOther = func() {}
						if tt.otherWindow == waylandWindow {
							d.warp(t, tt.at.Add(origin))
						}
					}

					// The position follows the cursor wherever it is, but
					// Xwayland only hears of a cursor that is on its own
					// windows, or that one of them holds with a button.
					at := &tt.at
					if tt.outside && !tt.drag && d.mapWaylandWindow != nil {
						at = nil
					}
					if !cursorIs(tt.outside, at, tt.drag) {
						s := &u.inputState
						t.Errorf("CursorOutside = %v at %v, %v with the left button pressed = %v; want %v at %v with it %v",
							s.CursorOutside, s.CursorX, s.CursorY, s.MouseButtonPressed[MouseButton0], tt.outside, tt.at, tt.drag)
					}
				})
			}
		})
	}
}

// otherWindow is a kind of window that covers the window under test.
type otherWindow int

const (
	noWindow otherWindow = iota
	// xWindow is a window of another client of the X server.
	xWindow
	// xWindowNoInput is an xWindow that takes no input, as the overlay
	// window of a compositing manager does.
	xWindowNoInput
	// waylandWindow is a window of a client of the Wayland compositor that
	// the X server is itself a client of. The X server does not know it.
	waylandWindow
)

// desktop is an X server running for a test, with what differs between the
// ways to run one.
type desktop struct {
	conn *xgb.Conn
	root xproto.Window

	// reparents reports that each window gets a frame, an X window of a
	// window manager, with a title bar.
	reparents bool

	// place moves the window of u to a position on the screen, give or
	// take the decoration around it.
	place func(t *testing.T, u *UserInterface, pos image.Point)

	// warp moves the cursor to a position on the screen.
	warp func(t *testing.T, pos image.Point)

	// button presses or releases the left mouse button.
	button func(t *testing.T, pressed bool)

	// mapWaylandWindow shows the window of a Wayland client over r, above
	// the X windows, and returns a function that closes it. It is nil
	// unless the X server is Xwayland.
	mapWaylandWindow func(t *testing.T, r image.Rectangle) (close func())
}

// resizeWindow resizes the X window and returns once GLFW has delivered the
// resulting framebuffer size event to the UserInterface.
func resizeWindow(t *testing.T, u *UserInterface, width, height int) {
	t.Helper()

	delivered := false
	if _, err := u.window.SetFramebufferSizeCallback(func(w *glfw.Window, fw, fh int) {
		u.defaultFramebufferSizeCallback(w, fw, fh)
		delivered = true
	}); err != nil {
		t.Fatalf("SetFramebufferSizeCallback: %v", err)
	}
	defer func() {
		if _, err := u.window.SetFramebufferSizeCallback(u.defaultFramebufferSizeCallback); err != nil {
			t.Errorf("SetFramebufferSizeCallback: %v", err)
		}
	}()

	if err := u.window.SetSize(width, height); err != nil {
		t.Fatalf("SetSize(%d, %d): %v", width, height, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !delivered {
		if time.Now().After(deadline) {
			t.Fatalf("no framebuffer size event after SetSize(%d, %d)", width, height)
		}
		if err := glfw.PollEvents(); err != nil {
			t.Fatalf("PollEvents: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
}

// startXvfb runs a headless X server for the duration of the test and points
// DISPLAY at it. Xvfb picks a free display number, so this does not collide
// with the X servers of other packages' tests running in parallel.
func startXvfb(t *testing.T) {
	t.Helper()

	if _, err := exec.LookPath("Xvfb"); err != nil {
		t.Skip("Xvfb is not installed")
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// Without -noreset the server resets whenever its last client goes, and
	// turns away those that connect in the meantime.
	cmd := exec.Command("Xvfb", "-displayfd", "3", "-noreset", "-screen", "0", "1024x768x24")
	cmd.ExtraFiles = []*os.File{w}
	err = cmd.Start()
	w.Close()
	if err != nil {
		t.Fatalf("start Xvfb: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	// Xvfb writes the display number once it accepts clients, and the read
	// fails instead if it exits first.
	display, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatalf("read the Xvfb display number: %v", err)
	}
	t.Setenv("DISPLAY", ":"+strings.TrimSpace(display))
}

// startXvfbDesktop runs a headless X server for the duration of the test,
// along with the window manager that the command starts, if any.
func startXvfbDesktop(t *testing.T, windowManager ...string) *desktop {
	t.Helper()

	startXvfb(t)
	conn, root := connectX(t)
	if len(windowManager) > 0 {
		startWindowManager(t, conn, root, windowManager...)
	}
	if err := xtest.Init(conn); err != nil {
		t.Fatalf("initialize the XTEST extension: %v", err)
	}
	return &desktop{
		conn:      conn,
		root:      root,
		reparents: len(windowManager) > 0,
		place: func(t *testing.T, u *UserInterface, pos image.Point) {
			t.Helper()
			if err := u.window.SetPos(pos.X, pos.Y); err != nil {
				t.Fatalf("SetPos: %v", err)
			}
		},
		warp: func(t *testing.T, pos image.Point) {
			t.Helper()
			err := xproto.WarpPointerChecked(conn, xproto.WindowNone, root, 0, 0, 0, 0, int16(pos.X), int16(pos.Y)).Check()
			if err != nil {
				t.Fatalf("WarpPointer: %v", err)
			}
		},
		button: func(t *testing.T, pressed bool) {
			t.Helper()
			event := byte(xproto.ButtonRelease)
			if pressed {
				event = xproto.ButtonPress
			}
			const leftButton, now, here = 1, 0, 0
			err := xtest.FakeInputChecked(conn, event, leftButton, now, root, here, here, 0).Check()
			if err != nil {
				t.Fatalf("FakeInput: %v", err)
			}
		},
	}
}

// startSwayDesktop runs sway, a Wayland compositor, on a headless screen for
// the duration of the test, with Xwayland as the X server of its X clients.
// It draws a title bar above each window itself, with no X window for it.
func startSwayDesktop(t *testing.T) *desktop {
	t.Helper()

	for _, name := range []string{"sway", "swaymsg", "Xwayland", "foot"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("%s is not installed", name)
		}
	}
	// sway refuses to run as root, and Xwayland only lets in the user it
	// runs as.
	if os.Geteuid() == 0 {
		t.Skip("sway does not run as root")
	}

	// The session is in a directory of its own, where sway and its clients
	// find no configuration of the user.
	dir := t.TempDir()
	command := func(name string, args ...string) *exec.Cmd {
		cmd := exec.Command(name, args...)
		cmd.Env = append(os.Environ(), "HOME="+dir, "XDG_RUNTIME_DIR="+dir)
		return cmd
	}

	// sway tells the programs it starts where it and its X server listen.
	sockets := filepath.Join(dir, "sockets")
	screen := image.Pt(1024, 768)
	config := filepath.Join(dir, "config")
	err := os.WriteFile(config, []byte(fmt.Sprintf(`output * resolution %dx%d position 0 0
default_floating_border normal
for_window [shell="xwayland"] floating enable
for_window [app_id="other"] floating enable
exec sh -c 'echo "$DISPLAY $WAYLAND_DISPLAY $SWAYSOCK" > %[3]s.tmp && mv %[3]s.tmp %[3]s'
`, screen.X, screen.Y, sockets)), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	cmd := command("sway", "--config", config)
	cmd.Env = append(cmd.Env, "WLR_BACKENDS=headless", "WLR_RENDERER=pixman")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sway: %v", err)
	}
	t.Cleanup(func() {
		// sway stops its X server when asked to stop.
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	})
	var display, waylandDisplay, swaySocket string
	deadline := time.Now().Add(10 * time.Second)
	for {
		b, err := os.ReadFile(sockets)
		if err == nil {
			if _, err := fmt.Sscan(string(b), &display, &waylandDisplay, &swaySocket); err != nil {
				t.Fatalf("sway reported the sockets %q: %v", b, err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sway did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Setenv("DISPLAY", display)

	// msg runs a sway command, again until the window it is for shows.
	msg := func(t *testing.T, command string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			out, err := exec.Command("swaymsg", "--socket", swaySocket, command).CombinedOutput()
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("swaymsg %s: %v\n%s", command, err, out)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	conn, root := connectX(t)
	warp, button := startVirtualPointer(t, filepath.Join(dir, waylandDisplay), screen)

	// windowBounds returns where the window of the Wayland client with
	// appID is on the screen, title bar included, or false if there is no
	// such window.
	windowBounds := func(t *testing.T, appID string) (image.Rectangle, bool) {
		t.Helper()
		out, err := exec.Command("swaymsg", "--socket", swaySocket, "--type", "get_tree", "--raw").Output()
		if err != nil {
			t.Fatalf("swaymsg --type get_tree: %v", err)
		}
		type rect struct{ X, Y, Width, Height int }
		type node struct {
			AppID         string `json:"app_id"`
			Rect          rect
			DecoRect      rect `json:"deco_rect"`
			Nodes         []node
			FloatingNodes []node `json:"floating_nodes"`
		}
		var root node
		if err := json.Unmarshal(out, &root); err != nil {
			t.Fatalf("decode the tree sway reports: %v", err)
		}
		nodes := []node{root}
		for len(nodes) > 0 {
			n := nodes[0]
			nodes = append(nodes[1:], append(n.Nodes, n.FloatingNodes...)...)
			if n.AppID == appID {
				r := n.Rect
				return image.Rect(r.X, r.Y-n.DecoRect.Height, r.X+r.Width, r.Y+r.Height), true
			}
		}
		return image.Rectangle{}, false
	}

	return &desktop{
		conn:   conn,
		root:   root,
		warp:   warp,
		button: button,
		place: func(t *testing.T, u *UserInterface, pos image.Point) {
			t.Helper()
			xw, err := u.window.GetX11Window()
			if err != nil {
				t.Fatalf("GetX11Window: %v", err)
			}
			// A window shows once it has contents for the compositor.
			gc, err := xproto.NewGcontextId(conn)
			if err != nil {
				t.Fatalf("NewGcontextId: %v", err)
			}
			if err := xproto.CreateGCChecked(conn, gc, xproto.Drawable(xw), 0, nil).Check(); err != nil {
				t.Fatalf("CreateGC: %v", err)
			}
			width, height, err := u.window.GetSize()
			if err != nil {
				t.Fatalf("GetSize: %v", err)
			}
			fill := []xproto.Rectangle{{Width: uint16(width), Height: uint16(height)}}
			if err := xproto.PolyFillRectangleChecked(conn, xproto.Drawable(xw), gc, fill).Check(); err != nil {
				t.Fatalf("PolyFillRectangle: %v", err)
			}
			// sway places the windows of its X clients itself.
			msg(t, fmt.Sprintf(`[shell="xwayland"] move absolute position %d %d`, pos.X, pos.Y))
		},
		mapWaylandWindow: func(t *testing.T, r image.Rectangle) func() {
			t.Helper()
			// foot sizes its window in whole cells unless told otherwise,
			// which leaves it smaller than asked for.
			cmd := command("foot", "--app-id=other", "--override=resize-by-cells=no", "sleep", "infinity")
			cmd.Env = append(cmd.Env, "WAYLAND_DISPLAY="+waylandDisplay)
			if err := cmd.Start(); err != nil {
				t.Fatalf("start foot: %v", err)
			}
			msg(t, fmt.Sprintf(`[app_id="other"] resize set %d %d, move absolute position %d %d`,
				r.Dx(), r.Dy(), r.Min.X, r.Min.Y))
			// The client resizes its window asynchronously.
			deadline := time.Now().Add(10 * time.Second)
			for {
				bounds, _ := windowBounds(t, "other")
				if bounds == r {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the Wayland client's window is at %v; want %v", bounds, r)
				}
				time.Sleep(10 * time.Millisecond)
			}
			return func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				// sway takes the window down after its client is gone.
				deadline := time.Now().Add(10 * time.Second)
				for {
					if _, ok := windowBounds(t, "other"); !ok {
						return
					}
					if time.Now().After(deadline) {
						t.Fatal("sway kept the window of a client that is gone")
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
		},
	}
}

// startVirtualPointer returns a function that moves the cursor of the
// Wayland compositor listening at socket to a position on its screen, and
// one that presses or releases the left mouse button. It plugs a pointer of
// its own into the compositor for the duration of the test, with the
// wlr-virtual-pointer protocol, and speaks just enough of the Wayland wire
// format for that: a message is the ID of the object it is for, its size and
// opcode, and its arguments.
func startVirtualPointer(t *testing.T, socket string, screen image.Point) (warp func(t *testing.T, pos image.Point), button func(t *testing.T, pressed bool)) {
	t.Helper()

	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatalf("connect to the Wayland compositor: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	// The client names the objects it creates, counting up from the
	// display, which is 1.
	const wlDisplay = 1
	lastID := uint32(wlDisplay)
	newID := func() uint32 {
		lastID++
		return lastID
	}
	request := func(t *testing.T, object uint32, opcode uint16, args ...interface{}) {
		t.Helper()
		msg := make([]byte, 8)
		appendUint32 := func(v uint32) {
			msg = append(msg, 0, 0, 0, 0)
			binary.LittleEndian.PutUint32(msg[len(msg)-4:], v)
		}
		for _, arg := range args {
			switch arg := arg.(type) {
			case uint32:
				appendUint32(arg)
			case string:
				// Its length, then the string, ending in a NUL and padded
				// to 32 bits.
				appendUint32(uint32(len(arg) + 1))
				msg = append(msg, arg...)
				msg = append(msg, make([]byte, 4-len(arg)%4)...)
			default:
				t.Fatalf("unsupported argument %v", arg)
			}
		}
		binary.LittleEndian.PutUint32(msg, object)
		binary.LittleEndian.PutUint32(msg[4:], uint32(len(msg))<<16|uint32(opcode))
		if _, err := conn.Write(msg); err != nil {
			t.Fatalf("write to the Wayland compositor: %v", err)
		}
	}
	// roundTrip returns once the compositor has acted on every request so
	// far, after passing the events it sent in the meantime to event.
	roundTrip := func(t *testing.T, event func(object uint32, opcode uint16, args []byte)) {
		t.Helper()
		callback := newID()
		request(t, wlDisplay, 0 /* sync */, callback)
		for {
			var header [8]byte
			if _, err := io.ReadFull(conn, header[:]); err != nil {
				t.Fatalf("read from the Wayland compositor: %v", err)
			}
			object := binary.LittleEndian.Uint32(header[:])
			sizeAndOpcode := binary.LittleEndian.Uint32(header[4:])
			opcode := uint16(sizeAndOpcode)
			args := make([]byte, sizeAndOpcode>>16-8)
			if _, err := io.ReadFull(conn, args); err != nil {
				t.Fatalf("read from the Wayland compositor: %v", err)
			}
			switch {
			case object == wlDisplay && opcode == 0 /* error */ :
				t.Fatalf("the Wayland compositor reported an error: %q", args[12:])
			case object == callback:
				return
			case event != nil:
				event(object, opcode, args)
			}
		}
	}

	const managerInterface = "zwlr_virtual_pointer_manager_v1"
	registry := newID()
	request(t, wlDisplay, 1 /* get_registry */, registry)
	var managerName uint32
	roundTrip(t, func(object uint32, opcode uint16, args []byte) {
		// The registry announces a global with its name, its interface
		// and its version.
		if object != registry || opcode != 0 /* global */ {
			return
		}
		size := binary.LittleEndian.Uint32(args[4:])
		if string(args[8:8+size-1]) == managerInterface {
			managerName = binary.LittleEndian.Uint32(args)
		}
	})
	if managerName == 0 {
		t.Fatalf("the Wayland compositor has no %s", managerInterface)
	}
	manager := newID()
	request(t, registry, 0 /* bind */, managerName, managerInterface, uint32(1), manager)
	pointer := newID()
	const noSeat = uint32(0)
	request(t, manager, 0 /* create_virtual_pointer */, noSeat, pointer)
	roundTrip(t, nil)

	const timestamp = uint32(0)
	warp = func(t *testing.T, pos image.Point) {
		t.Helper()
		// A real pointer gets to a position through the one next to it.
		// Xwayland counts on that motion once the cursor is back on one
		// of its windows: it holds on to the motion that took the cursor
		// away, and without another to replace it, applies it at the next
		// button event.
		for _, pos := range []image.Point{pos.Sub(image.Pt(1, 0)), pos} {
			request(t, pointer, 1 /* motion_absolute */, timestamp,
				uint32(pos.X), uint32(pos.Y), uint32(screen.X), uint32(screen.Y))
			request(t, pointer, 4 /* frame */)
		}
		roundTrip(t, nil)
	}
	button = func(t *testing.T, pressed bool) {
		t.Helper()
		// BTN_LEFT, as Linux names the left mouse button.
		const leftButton = uint32(0x110)
		state := uint32(0)
		if pressed {
			state = 1
		}
		request(t, pointer, 2 /* button */, timestamp, leftButton, state)
		request(t, pointer, 4 /* frame */)
		roundTrip(t, nil)
	}
	return warp, button
}

// connectX opens a connection of its own to the X server, to act on it as
// another client would, behind GLFW's back.
func connectX(t *testing.T) (*xgb.Conn, xproto.Window) {
	t.Helper()

	conn, err := xgb.NewConn()
	if err != nil {
		t.Fatalf("connect to the X server: %v", err)
	}
	t.Cleanup(conn.Close)
	return conn, xproto.Setup(conn).DefaultScreen(conn).Root
}

// startWindowManager runs a window manager for the duration of the test and
// returns once it maps the windows of root's other clients.
func startWindowManager(t *testing.T, conn *xgb.Conn, root xproto.Window, command ...string) {
	t.Helper()

	if _, err := exec.LookPath(command[0]); err != nil {
		t.Skipf("%s is not installed", command[0])
	}
	cmd := exec.Command(command[0], command[1:]...)
	// What the window manager prints tells why it does not start, if it
	// does not. It is read once the window manager is gone.
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", command[0], err)
	}
	exited := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
	})

	// A window manager redirects the requests to map root's children to
	// itself before it is ready to serve them, and drops those made in
	// between. GLFW waits for a window it maps to show, so ask again until
	// a window does.
	probe, err := xproto.NewWindowId(conn)
	if err != nil {
		t.Fatalf("NewWindowId: %v", err)
	}
	screen := xproto.Setup(conn).DefaultScreen(conn)
	err = xproto.CreateWindowChecked(conn, screen.RootDepth, probe, root, 0, 0, 16, 16, 0,
		xproto.WindowClassInputOutput, screen.RootVisual, 0, nil).Check()
	if err != nil {
		t.Fatalf("CreateWindow: %v", err)
	}
	defer func() {
		if err := xproto.DestroyWindowChecked(conn, probe).Check(); err != nil {
			t.Errorf("DestroyWindow: %v", err)
		}
	}()

	// steps tells what became of the probe, in order, should the window
	// manager never show it.
	var steps []string
	fail := func(format string, args ...interface{}) {
		t.Helper()
		_ = cmd.Process.Kill()
		<-exited
		t.Fatalf("%s %s; %s; it exited with %v and printed:\n%s", command[0], fmt.Sprintf(format, args...),
			strings.Join(steps, ", then "), exitErr, output.String())
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		redirect, err := xproto.GetWindowAttributes(conn, root).Reply()
		if err != nil {
			t.Fatalf("GetWindowAttributes: %v", err)
		}
		step := "nothing redirected root's children"
		if redirect.AllEventMasks&xproto.EventMaskSubstructureRedirect != 0 {
			if err := xproto.MapWindowChecked(conn, probe).Check(); err != nil {
				t.Fatalf("MapWindow: %v", err)
			}
			time.Sleep(50 * time.Millisecond)
			mapped, err := xproto.GetWindowAttributes(conn, probe).Reply()
			if err != nil {
				t.Fatalf("GetWindowAttributes: %v", err)
			}
			if mapped.MapState == xproto.MapStateViewable {
				return
			}
			tree, err := xproto.QueryTree(conn, probe).Reply()
			if err != nil {
				t.Fatalf("QueryTree: %v", err)
			}
			parent := "a frame"
			if tree.Parent == root {
				parent = "root"
			}
			state := "unmapped"
			if mapped.MapState == xproto.MapStateUnviewable {
				state = "mapped in a hidden window"
			}
			step = fmt.Sprintf("the probe was %s, a child of %s", state, parent)
		}
		if len(steps) == 0 || steps[len(steps)-1] != step {
			steps = append(steps, step)
		}
		select {
		case <-exited:
			fail("exited before it showed a window")
		default:
		}
		if time.Now().After(deadline) {
			fail("did not start mapping windows")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// settledWindowPosition returns the position of the window on the screen
// once it stops changing. A window manager moves a window after it is
// mapped, to place it and to make room for its frame.
func settledWindowPosition(t *testing.T, u *UserInterface) image.Point {
	t.Helper()

	var pos image.Point
	deadline := time.Now().Add(5 * time.Second)
	for unchanged := 0; unchanged < 10; {
		if time.Now().After(deadline) {
			t.Fatalf("the window kept moving; last at %v", pos)
		}
		if err := glfw.PollEvents(); err != nil {
			t.Fatalf("PollEvents: %v", err)
		}
		x, y, err := u.window.GetPos()
		if err != nil {
			t.Fatalf("GetPos: %v", err)
		}
		if p := image.Pt(x, y); p == pos {
			unchanged++
		} else {
			pos, unchanged = p, 0
		}
		time.Sleep(10 * time.Millisecond)
	}
	return pos
}

// windowFrameTop returns the top edge on the screen of the frame a window
// manager reparented window into, or false if window is a child of root.
func windowFrameTop(t *testing.T, conn *xgb.Conn, root, window xproto.Window) (int, bool) {
	t.Helper()

	frame := window
	for {
		tree, err := xproto.QueryTree(conn, frame).Reply()
		if err != nil {
			t.Fatalf("QueryTree: %v", err)
		}
		if tree.Parent == root {
			break
		}
		frame = tree.Parent
	}
	if frame == window {
		return 0, false
	}
	geom, err := xproto.GetGeometry(conn, xproto.Drawable(frame)).Reply()
	if err != nil {
		t.Fatalf("GetGeometry: %v", err)
	}
	return int(geom.Y), true
}

// mapWindowAbove maps a window of the client behind conn over r, above
// every other window, and returns it. No window manager touches it. With
// noInput the window takes no input, so the pointer falls through it.
func mapWindowAbove(t *testing.T, conn *xgb.Conn, root xproto.Window, r image.Rectangle, noInput bool) xproto.Window {
	t.Helper()

	w, err := xproto.NewWindowId(conn)
	if err != nil {
		t.Fatalf("NewWindowId: %v", err)
	}
	screen := xproto.Setup(conn).DefaultScreen(conn)
	err = xproto.CreateWindowChecked(conn, screen.RootDepth, w, root,
		int16(r.Min.X), int16(r.Min.Y), uint16(r.Dx()), uint16(r.Dy()), 0,
		xproto.WindowClassInputOutput, screen.RootVisual,
		xproto.CwOverrideRedirect, []uint32{1}).Check()
	if err != nil {
		t.Fatalf("CreateWindow: %v", err)
	}
	if noInput {
		if err := shape.Init(conn); err != nil {
			t.Fatalf("initialize the shape extension: %v", err)
		}
		// No rectangles make an empty input region.
		err := shape.RectanglesChecked(conn, shape.SoSet, shape.SkInput,
			xproto.ClipOrderingUnsorted, w, 0, 0, nil).Check()
		if err != nil {
			t.Fatalf("set the input shape: %v", err)
		}
	}
	if err := xproto.MapWindowChecked(conn, w).Check(); err != nil {
		t.Fatalf("MapWindow: %v", err)
	}
	err = xproto.ConfigureWindowChecked(conn, w, xproto.ConfigWindowStackMode,
		[]uint32{xproto.StackModeAbove}).Check()
	if err != nil {
		t.Fatalf("raise the window: %v", err)
	}
	return w
}
