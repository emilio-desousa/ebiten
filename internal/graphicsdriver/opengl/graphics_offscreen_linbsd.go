// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

//go:build (freebsd || (linux && !android) || netbsd || openbsd) && !nintendosdk && !playstation5

package opengl

// #cgo LDFLAGS: -ldl
//
// #include <dlfcn.h>
// #include <stdint.h>
// #include <stdlib.h>
//
// // libEGL is loaded at run time, like libGL, so these declarations stand in
// // for the EGL headers.
// typedef int32_t EGLint;
// typedef unsigned int EGLBoolean;
// typedef unsigned int EGLenum;
// typedef void* EGLDisplay;
// typedef void* EGLConfig;
// typedef void* EGLContext;
// typedef void* EGLSurface;
//
// #define EGL_ALPHA_SIZE 0x3021
// #define EGL_BLUE_SIZE 0x3022
// #define EGL_GREEN_SIZE 0x3023
// #define EGL_RED_SIZE 0x3024
// #define EGL_SURFACE_TYPE 0x3033
// #define EGL_NONE 0x3038
// #define EGL_RENDERABLE_TYPE 0x3040
// #define EGL_EXTENSIONS 0x3055
// #define EGL_CONTEXT_MAJOR_VERSION 0x3098
// #define EGL_OPENGL_ES_API 0x30A0
// #define EGL_OPENGL_API 0x30A2
// #define EGL_CONTEXT_MINOR_VERSION 0x30FB
// #define EGL_CONTEXT_OPENGL_PROFILE_MASK 0x30FD
// #define EGL_PLATFORM_SURFACELESS_MESA 0x31DD
// #define EGL_PBUFFER_BIT 0x0001
// #define EGL_OPENGL_BIT 0x0008
// #define EGL_OPENGL_ES3_BIT 0x0040
// #define EGL_CONTEXT_OPENGL_CORE_PROFILE_BIT 0x0001
//
// typedef struct {
//   void* (*getProcAddress)(const char*);
//   EGLint (*getError)(void);
//   const char* (*queryString)(EGLDisplay, EGLint);
//   // eglGetPlatformDisplay or eglGetPlatformDisplayEXT: their attribute
//   // lists differ in type, and this file passes none.
//   EGLDisplay (*getPlatformDisplay)(EGLenum, void*, const void*);
//   EGLBoolean (*initialize)(EGLDisplay, EGLint*, EGLint*);
//   EGLBoolean (*bindAPI)(EGLenum);
//   EGLBoolean (*chooseConfig)(EGLDisplay, const EGLint*, EGLConfig*, EGLint, EGLint*);
//   EGLContext (*createContext)(EGLDisplay, EGLConfig, EGLContext, const EGLint*);
//   EGLBoolean (*makeCurrent)(EGLDisplay, EGLSurface, EGLSurface, EGLContext);
// } eglFuncs;
//
// // eglLoad fills f from libEGL, and returns the name of what it could not
// // find, or NULL.
// static const char* eglLoad(eglFuncs* f) {
//   void* lib = dlopen("libEGL.so.1", RTLD_LAZY);
//   if (!lib) {
//     lib = dlopen("libEGL.so", RTLD_LAZY);
//   }
//   if (!lib) {
//     return "libEGL.so.1";
//   }
// #define EGL_LOAD(field, name) if (!(f->field = dlsym(lib, name))) return name;
//   EGL_LOAD(getProcAddress, "eglGetProcAddress")
//   EGL_LOAD(getError, "eglGetError")
//   EGL_LOAD(queryString, "eglQueryString")
//   EGL_LOAD(initialize, "eglInitialize")
//   EGL_LOAD(bindAPI, "eglBindAPI")
//   EGL_LOAD(chooseConfig, "eglChooseConfig")
//   EGL_LOAD(createContext, "eglCreateContext")
//   EGL_LOAD(makeCurrent, "eglMakeCurrent")
// #undef EGL_LOAD
//   f->getPlatformDisplay = dlsym(lib, "eglGetPlatformDisplay");
//   if (!f->getPlatformDisplay) {
//     f->getPlatformDisplay = f->getProcAddress("eglGetPlatformDisplayEXT");
//   }
//   if (!f->getPlatformDisplay) {
//     return "eglGetPlatformDisplay";
//   }
//   return NULL;
// }
//
// static EGLint eglGetErrorCall(eglFuncs* f) {
//   return f->getError();
// }
// static const char* eglQueryStringCall(eglFuncs* f, EGLDisplay display, EGLint name) {
//   return f->queryString(display, name);
// }
// static EGLDisplay eglGetPlatformDisplayCall(eglFuncs* f, EGLenum platform) {
//   return f->getPlatformDisplay(platform, NULL, NULL);
// }
// static EGLBoolean eglInitializeCall(eglFuncs* f, EGLDisplay display) {
//   return f->initialize(display, NULL, NULL);
// }
// static EGLBoolean eglBindAPICall(eglFuncs* f, EGLenum api) {
//   return f->bindAPI(api);
// }
// static EGLBoolean eglChooseConfigCall(eglFuncs* f, EGLDisplay display, const EGLint* attribs, EGLConfig* config, EGLint* n) {
//   return f->chooseConfig(display, attribs, config, 1, n);
// }
// static EGLContext eglCreateContextCall(eglFuncs* f, EGLDisplay display, EGLConfig config, const EGLint* attribs) {
//   return f->createContext(display, config, NULL, attribs);
// }
// static EGLBoolean eglMakeCurrentCall(eglFuncs* f, EGLDisplay display, EGLContext context) {
//   return f->makeCurrent(display, NULL, NULL, context);
// }
import "C"

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unsafe"

	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver"
	"github.com/hajimehoshi/ebiten/v2/internal/graphicsdriver/opengl/gl"
)

// rgba8 is GL_RGBA8, a color-renderable format in OpenGL 3.2 and OpenGL ES
// 3.0.
const rgba8 = 0x8058

// offscreenGraphics is a Graphics without a window. Its EGL context has no
// surface, so the screen is a framebuffer of its own, backed by a
// renderbuffer of the screen's size that nothing presents.
type offscreenGraphics struct {
	*Graphics

	egl    *offscreenEGL
	screen framebufferNative
	color  renderbufferNative
}

// NewOffscreenGraphics creates an implementation of graphicsdriver.Graphics
// for OpenGL that needs neither a window nor a display connection: it renders
// with an EGL context on Mesa's surfaceless platform, into a framebuffer that
// is never presented. It uses OpenGL 3.2, or OpenGL ES 3.0 when the driver
// has no OpenGL 3.2 or EBITENGINE_OPENGL contains "es". SetGLFWWindow must not
// be called.
func NewOffscreenGraphics() (graphicsdriver.Graphics, error) {
	e, err := newOffscreenEGL()
	if err != nil {
		return nil, err
	}

	es := offscreenPrefersES()
	if err := e.createContext(es); err != nil {
		if es {
			return nil, err
		}
		es = true
		if errES := e.createContext(es); errES != nil {
			return nil, fmt.Errorf("%w; with OpenGL ES: %v", err, errES)
		}
	}

	ctx := gl.NewEGLContext(uintptr(unsafe.Pointer(e.funcs.getProcAddress)), es)
	return &offscreenGraphics{
		Graphics: newGraphics(ctx),
		egl:      e,
	}, nil
}

func offscreenPrefersES() bool {
	for _, t := range strings.Split(os.Getenv("EBITENGINE_OPENGL"), ",") {
		if strings.TrimSpace(t) == "es" {
			return true
		}
	}
	return false
}

func (g *offscreenGraphics) Initialize() error {
	if err := g.egl.makeCurrent(); err != nil {
		return err
	}
	if err := g.state.reset(&g.context); err != nil {
		return err
	}
	if g.screen == 0 {
		g.screen = framebufferNative(g.context.ctx.CreateFramebuffer())
		g.color = renderbufferNative(g.context.ctx.CreateRenderbuffer())
	}
	g.context.screenFramebuffer = g.screen
	return nil
}

func (g *offscreenGraphics) Reset() error {
	if err := g.state.reset(&g.context); err != nil {
		return err
	}
	g.context.screenFramebuffer = g.screen
	return nil
}

func (g *offscreenGraphics) End(present bool) error {
	g.context.ctx.Flush()
	if present {
		g.state.resetLastUniforms()
	}
	return nil
}

func (g *offscreenGraphics) NewScreenFramebufferImage(width, height int) (graphicsdriver.Image, error) {
	g.checkSize(width, height)

	c := &g.context
	c.bindRenderbuffer(g.color)
	c.ctx.RenderbufferStorage(gl.RENDERBUFFER, rgba8, int32(width), int32(height))
	c.bindFramebuffer(g.screen)
	c.ctx.FramebufferRenderbuffer(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.RENDERBUFFER, uint32(g.color))
	// A stencil buffer that the previous screen attached has the previous
	// size, which would leave the framebuffer incomplete. The new screen
	// attaches its own when it needs one.
	c.ctx.FramebufferRenderbuffer(gl.FRAMEBUFFER, gl.STENCIL_ATTACHMENT, gl.RENDERBUFFER, 0)
	if s := c.ctx.CheckFramebufferStatus(gl.FRAMEBUFFER); s != gl.FRAMEBUFFER_COMPLETE {
		return nil, fmt.Errorf("opengl: the offscreen screen framebuffer is incomplete: status 0x%x, glGetError 0x%x", s, c.ctx.GetError())
	}

	return g.Graphics.NewScreenFramebufferImage(width, height)
}

// offscreenEGL is an EGL display on Mesa's surfaceless platform, which needs
// no window system, and a context on it.
type offscreenEGL struct {
	funcs   C.eglFuncs
	display C.EGLDisplay
	context C.EGLContext
}

func newOffscreenEGL() (*offscreenEGL, error) {
	e := &offscreenEGL{}
	if missing := C.eglLoad(&e.funcs); missing != nil {
		return nil, fmt.Errorf("opengl: offscreen mode needs libEGL, but %s is missing", C.GoString(missing))
	}

	if !e.hasClientExtension("EGL_MESA_platform_surfaceless") {
		return nil, errors.New("opengl: offscreen mode needs Mesa's EGL, but EGL has no surfaceless platform (EGL_MESA_platform_surfaceless)")
	}
	e.display = C.eglGetPlatformDisplayCall(&e.funcs, C.EGL_PLATFORM_SURFACELESS_MESA)
	if e.display == 0 {
		return nil, e.error("eglGetPlatformDisplay")
	}
	if C.eglInitializeCall(&e.funcs, e.display) == 0 {
		return nil, e.error("eglInitialize")
	}
	return e, nil
}

func (e *offscreenEGL) hasClientExtension(name string) bool {
	// Client extensions belong to no display.
	exts := C.eglQueryStringCall(&e.funcs, 0, C.EGL_EXTENSIONS)
	if exts == nil {
		return false
	}
	for _, ext := range strings.Fields(C.GoString(exts)) {
		if ext == name {
			return true
		}
	}
	return false
}

// createContext creates an OpenGL ES 3.0 context if es is true, and an
// OpenGL 3.2 core profile one otherwise.
func (e *offscreenEGL) createContext(es bool) error {
	api := C.EGLenum(C.EGL_OPENGL_API)
	renderable := C.EGLint(C.EGL_OPENGL_BIT)
	contextAttribs := []C.EGLint{
		C.EGL_CONTEXT_MAJOR_VERSION, 3,
		C.EGL_CONTEXT_MINOR_VERSION, 2,
		C.EGL_CONTEXT_OPENGL_PROFILE_MASK, C.EGL_CONTEXT_OPENGL_CORE_PROFILE_BIT,
		C.EGL_NONE,
	}
	if es {
		api = C.EGL_OPENGL_ES_API
		renderable = C.EGL_OPENGL_ES3_BIT
		contextAttribs = []C.EGLint{
			C.EGL_CONTEXT_MAJOR_VERSION, 3,
			C.EGL_CONTEXT_MINOR_VERSION, 0,
			C.EGL_NONE,
		}
	}

	if C.eglBindAPICall(&e.funcs, api) == 0 {
		return e.error("eglBindAPI")
	}
	configAttribs := []C.EGLint{
		C.EGL_SURFACE_TYPE, C.EGL_PBUFFER_BIT,
		C.EGL_RENDERABLE_TYPE, renderable,
		C.EGL_RED_SIZE, 8,
		C.EGL_GREEN_SIZE, 8,
		C.EGL_BLUE_SIZE, 8,
		C.EGL_ALPHA_SIZE, 8,
		C.EGL_NONE,
	}
	var config C.EGLConfig
	var n C.EGLint
	if C.eglChooseConfigCall(&e.funcs, e.display, &configAttribs[0], &config, &n) == 0 {
		return e.error("eglChooseConfig")
	}
	if n == 0 {
		return errors.New("opengl: eglChooseConfig found no config")
	}
	e.context = C.eglCreateContextCall(&e.funcs, e.display, config, &contextAttribs[0])
	if e.context == nil {
		return e.error("eglCreateContext")
	}
	return nil
}

// makeCurrent makes the context current on the calling thread, without a
// surface, as EGL_KHR_surfaceless_context allows.
func (e *offscreenEGL) makeCurrent() error {
	if C.eglMakeCurrentCall(&e.funcs, e.display, e.context) == 0 {
		return e.error("eglMakeCurrent")
	}
	return nil
}

func (e *offscreenEGL) error(call string) error {
	return fmt.Errorf("opengl: %s failed: EGL error 0x%x", call, C.eglGetErrorCall(&e.funcs))
}
