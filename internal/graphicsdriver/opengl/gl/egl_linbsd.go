// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

//go:build (freebsd || linux || netbsd || openbsd) && !nintendosdk && !playstation5

package gl

// #include <stdint.h>
// #include <stdlib.h>
//
// static void* callGetProcAddress(uintptr_t fn, const char* name) {
//   return ((void*(*)(const char*))fn)(name);
// }
import "C"

import (
	"unsafe"
)

// eglGetProcAddress is the EGL function NewEGLContext was given. Once set,
// it looks every GL function up, and neither libGL nor libGLES is loaded.
var eglGetProcAddress uintptr

// NewEGLContext returns a Context for an EGL context, whose functions are
// looked up with getProcAddress, the address of eglGetProcAddress. isES
// reports whether the EGL context is an OpenGL ES one. The EGL
// implementation must return core functions too, as EGL 1.5 and
// EGL_KHR_get_all_proc_addresses require.
//
// A process has at most one OpenGL context: after NewEGLContext, every
// Context looks its functions up through EGL.
func NewEGLContext(getProcAddress uintptr, isES bool) Context {
	eglGetProcAddress = getProcAddress
	return &defaultContext{isES: isES}
}

func getProcAddressEGL(name string) uintptr {
	cname := C.CString(name)
	defer C.free(unsafe.Pointer(cname))
	return uintptr(C.callGetProcAddress(C.uintptr_t(eglGetProcAddress), cname))
}
