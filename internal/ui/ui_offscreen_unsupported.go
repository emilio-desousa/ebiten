// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

//go:build !((darwin && !ios) || ((freebsd || (linux && !android) || netbsd || openbsd) && !nintendosdk && !playstation5))

package ui

import (
	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver"
)

const offscreenSupported = false

func newOffscreenGraphicsDriver(GraphicsLibrary) (graphicsdriver.Graphics, GraphicsLibrary, error) {
	return nil, GraphicsLibraryUnknown, ErrOffscreenUnsupported
}
