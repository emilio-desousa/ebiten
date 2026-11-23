// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

//go:build (freebsd || (linux && !android) || netbsd || openbsd) && !nintendosdk && !playstation5

package ui

import (
	"errors"

	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver"
	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver/opengl"
)

const offscreenSupported = true

func newOffscreenGraphicsDriver(library GraphicsLibrary) (graphicsdriver.Graphics, GraphicsLibrary, error) {
	return newGraphicsDriver(offscreenGraphicsDriverCreator{}, library)
}

// offscreenGraphicsDriverCreator offers OpenGL through EGL, whose context
// needs no window or X display, unlike GLFW's.
type offscreenGraphicsDriverCreator struct{}

func (c offscreenGraphicsDriverCreator) newAuto() (graphicsdriver.Graphics, GraphicsLibrary, error) {
	g, err := c.newOpenGL()
	if err != nil {
		return nil, GraphicsLibraryUnknown, err
	}
	return g, GraphicsLibraryOpenGL, nil
}

func (offscreenGraphicsDriverCreator) newOpenGL() (graphicsdriver.Graphics, error) {
	return opengl.NewOffscreenGraphics()
}

func (offscreenGraphicsDriverCreator) newDirectX() (graphicsdriver.Graphics, error) {
	return nil, errors.New("ui: DirectX is not supported in this environment")
}

func (offscreenGraphicsDriverCreator) newMetal() (graphicsdriver.Graphics, error) {
	return nil, errors.New("ui: Metal is not supported in this environment")
}

func (offscreenGraphicsDriverCreator) newPlayStation5() (graphicsdriver.Graphics, error) {
	return nil, errors.New("ui: PlayStation 5 is not supported in this environment")
}
