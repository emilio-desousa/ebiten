// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

//go:build !ios

package ui

import (
	"errors"

	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver"
	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver/metal"
)

const offscreenSupported = true

func newOffscreenGraphicsDriver(library GraphicsLibrary) (graphicsdriver.Graphics, GraphicsLibrary, error) {
	return newGraphicsDriver(offscreenGraphicsDriverCreator{}, library)
}

// offscreenGraphicsDriverCreator offers only Metal: OpenGL needs a window
// to own its context.
type offscreenGraphicsDriverCreator struct{}

func (c offscreenGraphicsDriverCreator) newAuto() (graphicsdriver.Graphics, GraphicsLibrary, error) {
	g, err := c.newMetal()
	if err != nil {
		return nil, GraphicsLibraryUnknown, err
	}
	return g, GraphicsLibraryMetal, nil
}

func (offscreenGraphicsDriverCreator) newOpenGL() (graphicsdriver.Graphics, error) {
	return nil, errors.New("ui: OpenGL is not supported in offscreen mode")
}

func (offscreenGraphicsDriverCreator) newDirectX() (graphicsdriver.Graphics, error) {
	return nil, errors.New("ui: DirectX is not supported in this environment")
}

func (offscreenGraphicsDriverCreator) newMetal() (graphicsdriver.Graphics, error) {
	return metal.NewOffscreenGraphics()
}

func (offscreenGraphicsDriverCreator) newPlayStation5() (graphicsdriver.Graphics, error) {
	return nil, errors.New("ui: PlayStation 5 is not supported in this environment")
}
