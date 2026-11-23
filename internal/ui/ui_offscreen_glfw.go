// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

//go:build !android && !ios && !js && !nintendosdk && !playstation5

package ui

import (
	"image"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hajimehoshi/ebiten/v2/internal/graphicscommand"
)

// offscreenState replaces the GLFW window of a user interface created after
// SetOffscreen. The entry points in ui_glfw*.go that would reach GLFW branch
// here instead, which keeps this mode out of the upstream code paths.
type offscreenState struct {
	// frameCh holds a pending frame request. ScheduleFrame fills it without
	// blocking, so requests made while a frame runs collapse into one.
	frameCh chan struct{}
	monitor *Monitor
	window  offscreenWindow
}

func (u *UserInterface) initOffscreen(options *offscreenOptions) {
	s := options.deviceScaleFactor
	w := int(dipToGLFWPixel(float64(options.width), s))
	h := int(dipToGLFWPixel(float64(options.height), s))
	m := &Monitor{
		name:               "Offscreen",
		boundsInGLFWPixels: image.Rect(0, 0, w, h),
		contentScale:       s,
	}
	theMonitors.setOffscreen(m)
	u.setInitMonitor(m)

	u.offscreen = &offscreenState{
		frameCh: make(chan struct{}, 1),
		monitor: m,
		window: offscreenWindow{
			width:  options.width,
			height: options.height,
		},
	}
	// Nothing else wakes the loop before the game first asks for a frame.
	u.offscreen.scheduleFrame()
}

func (u *UserInterface) initOffscreenOnMainThread(options *RunOptions) error {
	g, lib, err := newOffscreenGraphicsDriver(options.GraphicsLibrary)
	if err != nil {
		return err
	}
	u.graphicsDriver = g
	u.setGraphicsLibrary(lib)
	u.graphicsDriver.SetTransparent(options.ScreenTransparent)
	return nil
}

func (u *UserInterface) loopOffscreenGame() error {
	defer func() {
		graphicscommand.Terminate()
		u.mainThread.Call(u.setTerminated)
	}()

	for {
		u.offscreen.waitForFrame(u.FPSMode())
		if err := u.error(); err != nil {
			return err
		}
		w, h := u.offscreen.window.Size()
		if err := u.context.updateFrame(u.graphicsDriver, float64(w), float64(h), u.offscreen.monitor.DeviceScaleFactor(), u); err != nil {
			return err
		}
	}
}

func (o *offscreenState) scheduleFrame() {
	select {
	case o.frameCh <- struct{}{}:
	default:
	}
}

// waitForFrame paces the loop the way a window would: with no display to
// synchronize with, vsync becomes a 60 Hz timer.
func (o *offscreenState) waitForFrame(mode FPSModeType) {
	switch mode {
	case FPSModeVsyncOffMinimum:
		<-o.frameCh
	case FPSModeVsyncOn:
		t := time.NewTimer(time.Second / 60)
		defer t.Stop()
		select {
		case <-o.frameCh:
		case <-t.C:
		}
	}
}

// offscreenWindow records the size and position a game sets; the size is the
// outside size of the next frame. Every other window operation does nothing.
type offscreenWindow struct {
	nullWindow

	m      sync.Mutex
	x      int
	y      int
	width  int
	height int
}

func (w *offscreenWindow) Position() (int, int) {
	w.m.Lock()
	defer w.m.Unlock()
	return w.x, w.y
}

func (w *offscreenWindow) SetPosition(x, y int) {
	w.m.Lock()
	defer w.m.Unlock()
	w.x, w.y = x, y
}

func (w *offscreenWindow) Size() (int, int) {
	w.m.Lock()
	defer w.m.Unlock()
	return w.width, w.height
}

func (w *offscreenWindow) SetSize(width, height int) {
	w.m.Lock()
	defer w.m.Unlock()
	w.width, w.height = width, height
}

// setOffscreen makes monitor the only monitor, without asking GLFW.
func (m *monitors) setOffscreen(monitor *Monitor) {
	m.m.Lock()
	m.monitors = []*Monitor{monitor}
	m.m.Unlock()
	atomic.StoreInt32(&m.updateCalled, 1)
}
