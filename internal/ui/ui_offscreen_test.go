// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

// Linux and the BSDs need Mesa's EGL, which the e2e tag stands for.

//go:build (darwin && !ios) || ((freebsd || (linux && !android) || netbsd || openbsd) && !nintendosdk && !playstation5 && e2e)

package ui_test

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
)

const (
	offscreenWait = 10 * time.Second

	// offscreenChildEnv makes TestOffscreen run the test itself, single
	// threaded if its value is "singlethread".
	offscreenChildEnv = "EBITENGINE_TEST_OFFSCREEN_CHILD"
)

type offscreenGame struct {
	draws chan func(screen *ebiten.Image)
	quit  int32

	m           sync.Mutex
	frames      int
	layoutW     int
	layoutH     int
	finalBounds image.Rectangle
}

func (g *offscreenGame) Update() error {
	if atomic.LoadInt32(&g.quit) != 0 {
		return ebiten.Termination
	}
	return nil
}

func (g *offscreenGame) Draw(screen *ebiten.Image) {
	g.m.Lock()
	g.frames++
	g.m.Unlock()

	// Keep the offscreen modified so that every frame draws the final screen.
	screen.Fill(color.RGBA{0x40, 0x80, 0xc0, 0xff})
	for {
		select {
		case f := <-g.draws:
			f(screen)
		default:
			return
		}
	}
}

func (g *offscreenGame) DrawFinalScreen(screen ebiten.FinalScreen, offscreen *ebiten.Image, geoM ebiten.GeoM) {
	g.m.Lock()
	g.finalBounds = screen.Bounds()
	g.m.Unlock()

	op := &ebiten.DrawImageOptions{}
	op.GeoM = geoM
	screen.DrawImage(offscreen, op)
}

func (g *offscreenGame) Layout(outsideWidth, outsideHeight int) (int, int) {
	g.m.Lock()
	defer g.m.Unlock()
	g.layoutW, g.layoutH = outsideWidth, outsideHeight
	return outsideWidth, outsideHeight
}

func (g *offscreenGame) frameCount() int {
	g.m.Lock()
	defer g.m.Unlock()
	return g.frames
}

func (g *offscreenGame) layoutSize() (int, int) {
	g.m.Lock()
	defer g.m.Unlock()
	return g.layoutW, g.layoutH
}

func (g *offscreenGame) finalScreenBounds() image.Rectangle {
	g.m.Lock()
	defer g.m.Unlock()
	return g.finalBounds
}

// inFrame runs f during the next frame's Draw and returns once it ran.
func (g *offscreenGame) inFrame(t *testing.T, f func(screen *ebiten.Image)) {
	t.Helper()
	done := make(chan struct{})
	select {
	case g.draws <- func(screen *ebiten.Image) {
		defer close(done)
		f(screen)
	}:
	case <-time.After(offscreenWait):
		t.Fatal("timed out queuing a function for the next frame")
	}
	ebiten.ScheduleFrame()
	select {
	case <-done:
	case <-time.After(offscreenWait):
		t.Fatal("timed out waiting for a frame")
	}
}

func (g *offscreenGame) stop() {
	atomic.StoreInt32(&g.quit, 1)
	ebiten.ScheduleFrame()
}

func TestOffscreen(t *testing.T) {
	if mode := os.Getenv(offscreenChildEnv); mode != "" {
		testOffscreen(t, mode == "singlethread")
		return
	}

	// SetOffscreen must come before anything initializes the user
	// interface, as other tests in this binary do, so every case runs in a
	// process of its own.
	type offscreenCase struct {
		name string
		env  []string
	}
	tests := []offscreenCase{
		{name: "SingleThread", env: []string{offscreenChildEnv + "=singlethread"}},
		{name: "MultiThread", env: []string{offscreenChildEnv + "=multithread"}},
	}
	if runtime.GOOS != "darwin" {
		tests = append(tests,
			offscreenCase{name: "OpenGLES/SingleThread", env: []string{offscreenChildEnv + "=singlethread", "EBITENGINE_OPENGL=es"}},
			offscreenCase{name: "OpenGLES/MultiThread", env: []string{offscreenChildEnv + "=multithread", "EBITENGINE_OPENGL=es"}},
		)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestOffscreen$", "-test.v")
			cmd.Env = append(os.Environ(), tt.env...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}

func testOffscreen(t *testing.T, singleThread bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const width, height, scale = 320, 240, 2.0
	ebiten.SetOffscreen(width, height, scale)
	if err := ebiten.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	ebiten.SetFPSMode(ebiten.FPSModeVsyncOffMinimum)

	g := &offscreenGame{draws: make(chan func(*ebiten.Image), 1)}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer g.stop()

		t.Run("SetOffscreenAfterInitPanics", func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("SetOffscreen after Init did not panic")
				}
			}()
			ebiten.SetOffscreen(width, height, scale)
		})

		t.Run("Monitor", func(t *testing.T) {
			m := ebiten.Monitor()
			if w, h := m.Size(); w != width || h != height {
				t.Errorf("Monitor().Size() = %d, %d; want %d, %d", w, h, width, height)
			}
			if s := m.DeviceScaleFactor(); s != scale {
				t.Errorf("Monitor().DeviceScaleFactor() = %v; want %v", s, scale)
			}
			if n := len(ebiten.AppendMonitors(nil)); n != 1 {
				t.Errorf("len(AppendMonitors(nil)) = %d; want 1", n)
			}
		})

		t.Run("InitialSize", func(t *testing.T) {
			g.inFrame(t, func(*ebiten.Image) {})
			g.inFrame(t, func(*ebiten.Image) {})
			if w, h := g.layoutSize(); w != width || h != height {
				t.Errorf("Layout got %d, %d; want %d, %d", w, h, width, height)
			}
			want := image.Rect(0, 0, width*scale, height*scale)
			if b := g.finalScreenBounds(); b != want {
				t.Errorf("final screen bounds = %v; want %v", b, want)
			}
			if !ebiten.IsFocused() {
				t.Error("IsFocused() = false; want true")
			}
			if !ebiten.IsWindowHovered() {
				t.Error("IsWindowHovered() = false; want true")
			}
		})

		t.Run("ReadPixels", func(t *testing.T) {
			var got []byte
			g.inFrame(t, func(*ebiten.Image) {
				src := ebiten.NewImage(4, 4)
				src.Fill(color.RGBA{0x12, 0x34, 0x56, 0xff})
				dst := ebiten.NewImage(4, 4)
				dst.DrawImage(src, nil)
				got = make([]byte, 4*4*4)
				dst.ReadPixels(got)
			})
			want := bytes.Repeat([]byte{0x12, 0x34, 0x56, 0xff}, 4*4)
			if !bytes.Equal(got, want) {
				t.Errorf("ReadPixels = %v; want %v", got, want)
			}
		})

		t.Run("FramesRunOnlyWhenScheduled", func(t *testing.T) {
			g.inFrame(t, func(*ebiten.Image) {})
			// A request made while the last frame ran can start one more.
			time.Sleep(50 * time.Millisecond)
			n := g.frameCount()
			time.Sleep(200 * time.Millisecond)
			if got := g.frameCount(); got != n {
				t.Fatalf("%d frames ran without ScheduleFrame", got-n)
			}
			ebiten.ScheduleFrame()
			deadline := time.Now().Add(offscreenWait)
			for g.frameCount() == n {
				if time.Now().After(deadline) {
					t.Fatal("ScheduleFrame did not run a frame")
				}
				time.Sleep(time.Millisecond)
			}
		})

		t.Run("SetWindowSize", func(t *testing.T) {
			const w, h = 200, 100
			ebiten.SetWindowSize(w, h)
			g.inFrame(t, func(*ebiten.Image) {})
			g.inFrame(t, func(*ebiten.Image) {})
			if gw, gh := g.layoutSize(); gw != w || gh != h {
				t.Errorf("Layout got %d, %d; want %d, %d", gw, gh, w, h)
			}
			if gw, gh := ebiten.WindowSize(); gw != w || gh != h {
				t.Errorf("WindowSize() = %d, %d; want %d, %d", gw, gh, w, h)
			}
			want := image.Rect(0, 0, w*scale, h*scale)
			if b := g.finalScreenBounds(); b != want {
				t.Errorf("final screen bounds = %v; want %v", b, want)
			}
		})
	}()

	if err := ebiten.RunGameWithOptions(g, &ebiten.RunGameOptions{SingleThread: singleThread}); err != nil {
		t.Errorf("RunGameWithOptions: %v", err)
	}
	wg.Wait()
}
