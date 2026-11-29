// Copyright 2015 Hajime Hoshi
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build !android && !ios && !js && !nintendosdk && !playstation5

package ui

import (
	"math"

	"github.com/hajimehoshi/ebiten/v2/internal/gamepad"
	"github.com/hajimehoshi/ebiten/v2/internal/glfw"
)

var glfwMouseButtonToMouseButton = map[glfw.MouseButton]MouseButton{
	glfw.MouseButtonLeft:   MouseButton0,
	glfw.MouseButtonMiddle: MouseButton1,
	glfw.MouseButtonRight:  MouseButton2,
	glfw.MouseButton4:      MouseButton3,
	glfw.MouseButton5:      MouseButton4,
}

func (u *UserInterface) registerInputCallbacks() error {
	if _, err := u.window.SetInputCharCallback(func(w *glfw.Window, char rune, mods glfw.ModifierKey, normalText bool, source glfw.InputSource) {
		// As this function is called from GLFW callbacks, the current thread is main.
		u.m.Lock()
		defer u.m.Unlock()
		u.inputState.appendTextInput(char, KeyModifier(mods), normalText, InputSource(source))
	}); err != nil {
		return err
	}

	if _, err := u.window.SetScrollCallback(func(w *glfw.Window, xoff float64, yoff float64) {
		// As this function is called from GLFW callbacks, the current thread is main.
		u.m.Lock()
		defer u.m.Unlock()
		u.inputState.WheelX += xoff
		u.inputState.WheelY += yoff
	}); err != nil {
		return err
	}

	if _, err := u.window.SetInputKeyCallback(func(w *glfw.Window, key glfw.Key, scancode int, action glfw.Action, mods glfw.ModifierKey, source glfw.InputSource, char, shiftChar rune) {
		// As this function is called from GLFW callbacks, the current thread is main.
		u.m.Lock()
		defer u.m.Unlock()
		uiKey, ok := glfwKeyToUIKey[key]
		if !ok {
			return
		}
		u.inputState.appendKeyEvent(uiKey, KeyAction(action), KeyModifier(mods), InputSource(source), char, shiftChar)
	}); err != nil {
		return err
	}

	return nil
}

// updateInputStateImpl must be called from the main thread.
func (u *UserInterface) updateInputStateImpl() error {
	u.m.Lock()
	defer u.m.Unlock()

	// Key state is now tracked via discrete key events from the
	// SetKeyCallback registered in registerInputCallbacks.
	// The per-frame GetKey polling loop has been removed.

	for gb, ub := range glfwMouseButtonToMouseButton {
		s, err := u.window.GetMouseButton(gb)
		if err != nil {
			return err
		}
		u.inputState.MouseButtonPressed[ub] = s == glfw.Press
	}

	m, ok, err := u.currentMonitor()
	if err != nil {
		return err
	}
	s := 1.0
	if ok {
		s = m.DeviceScaleFactor()
	}

	// The cursor position does not tell whether the cursor is over this
	// window: it follows the cursor over a window that covers this one,
	// or goes stale there. Only the window system can tell. Ask it before
	// the position, so that a cursor arriving in between is still outside
	// for this frame, where its position does not count, rather than on
	// the window at the position it had before.
	hovered, err := u.window.GetAttrib(glfw.Hovered)
	if err != nil {
		return err
	}
	u.inputState.CursorOutside = hovered == glfw.False

	cx, cy := u.savedCursorX, u.savedCursorY
	defer func() {
		u.savedCursorX = math.NaN()
		u.savedCursorY = math.NaN()
	}()

	if !math.IsNaN(cx) && !math.IsNaN(cy) {
		cx2, cy2 := u.context.logicalPositionToClientPosition(cx, cy, s)
		cx2 = dipToGLFWPixel(cx2, s)
		cy2 = dipToGLFWPixel(cy2, s)
		if err := u.window.SetCursorPos(cx2, cy2); err != nil {
			return err
		}
	} else {
		cx2, cy2, err := u.window.GetCursorPos()
		if err != nil {
			return err
		}
		cx2 = dipFromGLFWPixel(cx2, s)
		cy2 = dipFromGLFWPixel(cy2, s)
		cx, cy = u.context.clientPositionToLogicalPosition(cx2, cy2, s)
	}

	// AdjustPosition can return NaN at the initialization.
	if !math.IsNaN(cx) && !math.IsNaN(cy) {
		u.inputState.CursorX, u.inputState.CursorY = cx, cy
	}

	// The drag position arrives in client coordinates, like the cursor
	// position, and must go through the same conversion so that both
	// describe the same point on the screen.
	dx, dy := u.context.clientPositionToLogicalPosition(
		dipFromGLFWPixel(u.dragX, s), dipFromGLFWPixel(u.dragY, s), s)
	if !math.IsNaN(dx) && !math.IsNaN(dy) {
		u.inputState.DragX, u.inputState.DragY = dx, dy
	}
	u.inputState.Dragging = u.dragging

	if err := gamepad.Update(); err != nil {
		return err
	}
	return nil
}

func (u *UserInterface) saveCursorPosition() {
	u.m.Lock()
	defer u.m.Unlock()

	u.savedCursorX = u.inputState.CursorX
	u.savedCursorY = u.inputState.CursorY
}
