//go:build linux && cgo

package main

/*
#cgo CFLAGS: -O2
#cgo LDFLAGS: -lEGL -lGLESv2 -lX11 -lm
#include <EGL/egl.h>
#include <EGL/eglext.h>
#include <GLES3/gl3.h>
#include <X11/Xlib.h>
#include <X11/keysym.h>
#include <X11/Xutil.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static EGLDisplay g_dpy = EGL_NO_DISPLAY;
static EGLContext g_ctx = EGL_NO_CONTEXT;
static EGLSurface g_surf = EGL_NO_SURFACE;
static EGLConfig  g_cfg = 0;
static int g_w = 0, g_h = 0;
static GLuint g_fbo = 0, g_color = 0, g_depth = 0;
static GLuint g_progScene = 0, g_progSky = 0, g_progSkin = 0;
static GLuint g_texArray = 0;
static GLuint g_skins[64];
static int g_skinCount = 0;
static GLuint g_emptyVao = 0, g_skyVao = 0, g_skyVbo = 0;
static char g_err[512] = {0};

// ---------- 六书 2.0 原生窗口 / 输入 / HUD 状态 ----------
// 键位编号（与 Go 侧 keyBit 表一一对应）：
// 0 W 1 A 2 S 3 D 4 空格 5 左Shift 6 左Ctrl 7 Esc 8 F2 9 F3
// 10..18 数字键 1..9  19 E  20 Q  21 回车 22 R  23 F  24 Tab
static Display* g_xdpy = NULL;
static Window g_xwin = 0;
static int g_windowed = 0;
static int g_should_close = 0;
static unsigned int g_keys = 0;
static unsigned int g_buttons = 0;
static unsigned int g_keys_pressed = 0;   // 自上次轮询以来新按下的键（即使立刻松开也不丢）
static unsigned int g_buttons_pressed = 0;
static int g_mdx = 0, g_mdy = 0, g_wheel = 0;
static int g_capture = 0;
static GLuint g_progLine = 0, g_progHud = 0, g_hudTex = 0;
static GLuint g_lineVao = 0, g_lineVbo = 0, g_hudVao = 0, g_hudVbo = 0;
static int g_hudW = 0, g_hudH = 0, g_hudHas = 0;

typedef struct {
    GLuint vao, vbo, ibo;
    int nIdx;
    int used;
} GLMesh;
#define MAX_MESH 4096
static GLMesh g_meshes[MAX_MESH];

static GLuint compile_shader(GLenum type, const char* src) {
    GLuint s = glCreateShader(type);
    glShaderSource(s, 1, &src, NULL);
    glCompileShader(s);
    GLint ok = 0; glGetShaderiv(s, GL_COMPILE_STATUS, &ok);
    if (!ok) {
        GLint n = 0; glGetShaderiv(s, GL_INFO_LOG_LENGTH, &n);
        if (n > 500) n = 500;
        glGetShaderInfoLog(s, n, NULL, g_err);
        glDeleteShader(s);
        return 0;
    }
    return s;
}

static GLuint link_program(const char* vs, const char* fs) {
    GLuint v = compile_shader(GL_VERTEX_SHADER, vs);
    if (!v) return 0;
    GLuint f = compile_shader(GL_FRAGMENT_SHADER, fs);
    if (!f) { glDeleteShader(v); return 0; }
    GLuint p = glCreateProgram();
    glAttachShader(p, v); glAttachShader(p, f);
    glLinkProgram(p);
    GLint ok = 0; glGetProgramiv(p, GL_LINK_STATUS, &ok);
    glDeleteShader(v); glDeleteShader(f);
    if (!ok) {
        GLint n = 0; glGetProgramiv(p, GL_INFO_LOG_LENGTH, &n);
        if (n > 500) n = 500;
        glGetProgramInfoLog(p, n, NULL, g_err);
        glDeleteProgram(p);
        return 0;
    }
    return p;
}

static const char* SCENE_VS =
"#version 300 es\n"
"layout(location=0) in vec3 aPos;\n"
"layout(location=1) in vec2 aUV;\n"
"layout(location=2) in float aLayer;\n"
"layout(location=3) in vec3 aCol;\n"
"uniform mat4 uVP;\n"
"uniform vec3 uCam;\n"
"out vec2 vUV; out float vLayer; out vec3 vCol; out float vFogDepth;\n"
"void main(){\n"
"  gl_Position = uVP * vec4(aPos, 1.0);\n"
"  vUV = aUV; vLayer = aLayer; vCol = aCol;\n"
"  vFogDepth = distance(aPos, uCam);\n"
"}\n";

static const char* SCENE_FS =
"#version 300 es\n"
"precision highp float;\n"
"precision highp sampler2DArray;\n"
"uniform sampler2DArray uTex;\n"
"uniform vec3 uFogColor;\n"
"uniform vec2 uFog;\n"
"uniform float uAlphaCut;\n"
"uniform float uAlphaMul;\n"
"in vec2 vUV; in float vLayer; in vec3 vCol; in float vFogDepth;\n"
"out vec4 o;\n"
"void main(){\n"
"  vec4 t = texture(uTex, vec3(vUV, floor(vLayer + 0.5)));\n"
"  if (t.a < uAlphaCut) discard;\n"
"  vec3 c = t.rgb * vCol;\n"
"  float f = clamp((vFogDepth - uFog.x) / max(uFog.y - uFog.x, 0.001), 0.0, 1.0);\n"
"  c = mix(c, uFogColor, f*f*(3.0-2.0*f));\n"
"  o = vec4(c, t.a * uAlphaMul);\n"
"}\n";


static const char* SKIN_VS =
"#version 300 es\n"
"layout(location=0) in vec3 aPos;\n"
"layout(location=1) in vec2 aUV;\n"
"layout(location=2) in float aLayer;\n"
"layout(location=3) in vec3 aCol;\n"
"uniform mat4 uVP;\n"
"uniform vec3 uCam;\n"
"out vec2 vUV; out vec3 vCol; out float vFogDepth;\n"
"void main(){\n"
"  gl_Position = uVP * vec4(aPos, 1.0);\n"
"  vUV = aUV; vCol = aCol;\n"
"  vFogDepth = distance(aPos, uCam);\n"
"}\n";

static const char* SKIN_FS =
"#version 300 es\n"
"precision highp float;\n"
"uniform sampler2D uTex;\n"
"uniform vec3 uFogColor;\n"
"uniform vec2 uFog;\n"
"in vec2 vUV; in vec3 vCol; in float vFogDepth;\n"
"out vec4 o;\n"
"void main(){\n"
"  vec4 t = texture(uTex, vUV);\n"
"  if (t.a < 0.04) discard;\n"
"  vec3 c = t.rgb * vCol;\n"
"  float f = clamp((vFogDepth - uFog.x) / max(uFog.y - uFog.x, 0.001), 0.0, 1.0);\n"
"  c = mix(c, uFogColor, f*f*(3.0-2.0*f));\n"
"  o = vec4(c, 1.0);\n"
"}\n";

static const char* SKY_VS =
"#version 300 es\n"
"precision highp float;\n"
"layout(location=0) in vec2 aPos;\n"
"out vec2 vNdc;\n"
"void main(){ vNdc = aPos; gl_Position = vec4(aPos, 0.9999, 1.0); }\n";

static const char* SKY_FS =
"#version 300 es\n"
"precision highp float;\n"
"uniform vec3 uTop;\n"
"uniform vec3 uHorizon;\n"
"uniform vec3 uSunDir;\n"
"uniform vec3 uSunColor;\n"
"uniform vec3 uFwd;\n"
"uniform vec3 uRight;\n"
"uniform vec3 uUp;\n"
"uniform float uTanHalf;\n"
"uniform float uAspect;\n"
"in vec2 vNdc;\n"
"out vec4 o;\n"
"void main(){\n"
"  vec3 ray = normalize(uFwd + uRight * (vNdc.x * uTanHalf * uAspect) + uUp * (vNdc.y * uTanHalf));\n"
"  vec3 c;\n"
"  if (ray.y >= 0.0) {\n"
"    c = mix(uHorizon, uTop, pow(smoothstep(0.0, 0.72, ray.y), 0.75));\n"
"  } else {\n"
"    c = mix(uHorizon, uHorizon * 0.72, clamp(-ray.y * 2.6, 0.0, 1.0));\n"
"  }\n"
"  float sd = max(dot(ray, normalize(uSunDir)), 0.0);\n"
"  float sun = smoothstep(0.9978, 0.9988, sd);\n"
"  c += uSunColor * sun * 0.98;\n"
"  c += uSunColor * pow(sd, 24.0) * 0.22;\n"
"  o = vec4(c, 1.0);\n"
"}\n";

static int gl_set_err(const char* msg) {
    snprintf(g_err, sizeof(g_err), "%s", msg);
    return 0;
}

static int gl_common_init(int w, int h, int windowed) {
    g_err[0] = 0;
    if (g_ctx != EGL_NO_CONTEXT) return 1;
    g_w = w; g_h = h; g_windowed = windowed;
    if (windowed) {
        if (!g_xdpy || !g_xwin) return gl_set_err("X11 窗口尚未创建");
        g_dpy = eglGetDisplay((EGLNativeDisplayType)g_xdpy);
    } else {
        g_dpy = eglGetDisplay(EGL_DEFAULT_DISPLAY);
    }
    if (g_dpy == EGL_NO_DISPLAY) return gl_set_err("eglGetDisplay 失败：找不到显示设备");
    EGLint maj = 0, min = 0;
    if (!eglInitialize(g_dpy, &maj, &min)) return gl_set_err("eglInitialize 失败");
    EGLint attrs[] = {
        EGL_SURFACE_TYPE, (EGLint)(EGL_PBUFFER_BIT | (windowed ? EGL_WINDOW_BIT : 0)),
        EGL_RENDERABLE_TYPE, EGL_OPENGL_ES3_BIT,
        EGL_RED_SIZE, 8, EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8, EGL_ALPHA_SIZE, 8,
        EGL_DEPTH_SIZE, 24, EGL_NONE
    };
    EGLint n = 0;
    if (!eglChooseConfig(g_dpy, attrs, &g_cfg, 1, &n) || n < 1)
        return gl_set_err("eglChooseConfig 失败：没有 OpenGL ES 3 配置");
    if (windowed) {
        g_surf = eglCreateWindowSurface(g_dpy, g_cfg, (EGLNativeWindowType)g_xwin, NULL);
        if (g_surf == EGL_NO_SURFACE) return gl_set_err("创建 X11 窗口 EGL 表面失败");
        eglSwapInterval(g_dpy, 0);
    } else {
        EGLint pb[] = { EGL_WIDTH, 1, EGL_HEIGHT, 1, EGL_NONE };
        g_surf = eglCreatePbufferSurface(g_dpy, g_cfg, pb);
        if (g_surf == EGL_NO_SURFACE) return gl_set_err("创建 Pbuffer 表面失败");
    }
    EGLint ca[] = { EGL_CONTEXT_CLIENT_VERSION, 3, EGL_NONE };
    g_ctx = eglCreateContext(g_dpy, g_cfg, EGL_NO_CONTEXT, ca);
    if (g_ctx == EGL_NO_CONTEXT) return gl_set_err("创建 OpenGL ES 3 上下文失败");
    if (!eglMakeCurrent(g_dpy, g_surf, g_surf, g_ctx)) return gl_set_err("eglMakeCurrent 失败");

    g_progScene = link_program(SCENE_VS, SCENE_FS);
    if (!g_progScene) return 0;
    g_progSky = link_program(SKY_VS, SKY_FS);
    if (!g_progSky) return 0;

    glGenFramebuffers(1, &g_fbo); glBindFramebuffer(GL_FRAMEBUFFER, g_fbo);
    glGenTextures(1, &g_color); glBindTexture(GL_TEXTURE_2D, g_color);
    glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA8, w, h, 0, GL_RGBA, GL_UNSIGNED_BYTE, NULL);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR);
    glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, g_color, 0);
    glGenRenderbuffers(1, &g_depth); glBindRenderbuffer(GL_RENDERBUFFER, g_depth);
    glRenderbufferStorage(GL_RENDERBUFFER, GL_DEPTH_COMPONENT24, w, h);
    glFramebufferRenderbuffer(GL_FRAMEBUFFER, GL_DEPTH_ATTACHMENT, GL_RENDERBUFFER, g_depth);
    if (glCheckFramebufferStatus(GL_FRAMEBUFFER) != GL_FRAMEBUFFER_COMPLETE)
        return gl_set_err("离屏帧缓冲不完整");

    glGenVertexArrays(1, &g_emptyVao);
    float skyVerts[6] = { -1.f, -1.f, 3.f, -1.f, -1.f, 3.f };
    glGenVertexArrays(1, &g_skyVao); glBindVertexArray(g_skyVao);
    glGenBuffers(1, &g_skyVbo); glBindBuffer(GL_ARRAY_BUFFER, g_skyVbo);
    glBufferData(GL_ARRAY_BUFFER, sizeof(skyVerts), skyVerts, GL_STATIC_DRAW);
    glEnableVertexAttribArray(0);
    glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, (void*)0);
    glBindVertexArray(0);
    glViewport(0, 0, w, h);
    return 1;
}

int ls_gl_init(int w, int h) {
    return gl_common_init(w, h, 0);
}

// ---------- X11 窗口、输入与呈现 ----------
static void set_utf8_title(const char* title) {
    if (!g_xdpy || !g_xwin || !title) return;
    Atom netwm = XInternAtom(g_xdpy, "_NET_WM_NAME", False);
    Atom utf8 = XInternAtom(g_xdpy, "UTF8_STRING", False);
    if (netwm != None && utf8 != None)
        XChangeProperty(g_xdpy, g_xwin, netwm, utf8, 8, PropModeReplace,
                        (const unsigned char*)title, (int)strlen(title));
    XStoreName(g_xdpy, g_xwin, "liushu-mc");
    XFlush(g_xdpy);
}

int ls_gl_init_window(int w, int h, const char* title) {
    g_err[0] = 0;
    if (g_ctx != EGL_NO_CONTEXT) return 1;
    g_xdpy = XOpenDisplay(NULL);
    if (!g_xdpy) return gl_set_err("打不开 X11 显示（请检查 DISPLAY，或使用窗口模式时运行在 Xvfb 下）");
    int scr = DefaultScreen(g_xdpy);
    XSetWindowAttributes swa;
    memset(&swa, 0, sizeof(swa));
    swa.background_pixel = BlackPixel(g_xdpy, scr);
    swa.event_mask = KeyPressMask | KeyReleaseMask | ButtonPressMask | ButtonReleaseMask |
                     PointerMotionMask | StructureNotifyMask | FocusChangeMask | ExposureMask;
    g_xwin = XCreateWindow(g_xdpy, RootWindow(g_xdpy, scr), 0, 0, (unsigned)w, (unsigned)h, 0,
                           CopyFromParent, InputOutput, CopyFromParent,
                           CWBackPixel | CWEventMask, &swa);
    if (!g_xwin) return gl_set_err("XCreateWindow 失败");
    XSizeHints* sh = XAllocSizeHints();
    if (sh) {
        sh->flags = PMinSize | PMaxSize;
        sh->min_width = sh->max_width = w;
        sh->min_height = sh->max_height = h;
        XSetWMNormalHints(g_xdpy, g_xwin, sh);
        XFree(sh);
    }
    set_utf8_title(title);
    Atom wmDelete = XInternAtom(g_xdpy, "WM_DELETE_WINDOW", False);
    if (wmDelete != None) XSetWMProtocols(g_xdpy, g_xwin, &wmDelete, 1);
    XMapWindow(g_xdpy, g_xwin);
    XFlush(g_xdpy);
    // 等待窗口映射完成，避免首帧还没显示就退出
    for (int i = 0; i < 200; i++) {
        XEvent ev;
        if (!XPending(g_xdpy)) break;
        XNextEvent(g_xdpy, &ev);
        if (ev.type == MapNotify) break;
    }
    XSetInputFocus(g_xdpy, g_xwin, RevertToParent, CurrentTime);
    XFlush(g_xdpy);
    g_should_close = 0;
    if (gl_common_init(w, h, 1) == 0) {
        g_windowed = 0;
        return 0;
    }
    return 1;
}

void ls_gl_present(void) {
    if (!g_windowed || g_surf == EGL_NO_SURFACE) return;
    glDisable(GL_SCISSOR_TEST);
    glBindFramebuffer(GL_READ_FRAMEBUFFER, g_fbo);
    glReadBuffer(GL_COLOR_ATTACHMENT0);
    glBindFramebuffer(GL_DRAW_FRAMEBUFFER, 0);
    glBlitFramebuffer(0, 0, g_w, g_h, 0, 0, g_w, g_h, GL_COLOR_BUFFER_BIT, GL_NEAREST);
    glBindFramebuffer(GL_FRAMEBUFFER, g_fbo);
    eglSwapBuffers(g_dpy, g_surf);
}

void ls_gl_window_close(void) { g_should_close = 1; }
int ls_gl_window_should_close(void) { return g_should_close; }
void ls_gl_set_window_title(const char* title) { set_utf8_title(title); }

void ls_gl_set_mouse_capture(int on) {
    g_capture = on ? 1 : 0;
    if (!g_xdpy || !g_xwin) return;
    if (g_capture) {
        XGrabPointer(g_xdpy, g_xwin, True, PointerMotionMask | ButtonPressMask | ButtonReleaseMask,
                     GrabModeAsync, GrabModeAsync, g_xwin, None, CurrentTime);
        XWarpPointer(g_xdpy, None, g_xwin, 0, 0, 0, 0, g_w / 2, g_h / 2);
    } else {
        XUngrabPointer(g_xdpy, CurrentTime);
    }
    g_mdx = g_mdy = g_wheel = 0;
    XFlush(g_xdpy);
}

static unsigned int key_bit(KeySym ks) {
    switch (ks) {
    case XK_w: case XK_W: return 1u << 0;
    case XK_a: case XK_A: return 1u << 1;
    case XK_s: case XK_S: return 1u << 2;
    case XK_d: case XK_D: return 1u << 3;
    case XK_space: return 1u << 4;
    case XK_Shift_L: case XK_Shift_R: return 1u << 5;
    case XK_Control_L: case XK_Control_R: return 1u << 6;
    case XK_Escape: return 1u << 7;
    case XK_F2: return 1u << 8;
    case XK_F3: return 1u << 9;
    case XK_1: return 1u << 10;
    case XK_2: return 1u << 11;
    case XK_3: return 1u << 12;
    case XK_4: return 1u << 13;
    case XK_5: return 1u << 14;
    case XK_6: return 1u << 15;
    case XK_7: return 1u << 16;
    case XK_8: return 1u << 17;
    case XK_9: return 1u << 18;
    case XK_e: case XK_E: return 1u << 19;
    case XK_q: case XK_Q: return 1u << 20;
    case XK_Return: case XK_KP_Enter: return 1u << 21;
    case XK_r: case XK_R: return 1u << 22;
    case XK_f: case XK_F: return 1u << 23;
    case XK_Tab: return 1u << 24;
    default: return 0;
    }
}

// out[0]=按键位掩码 out[1]=横移 out[2]=纵移 out[3]=鼠标键位掩码 out[4]=滚轮 out[5]=窗口应关闭
void ls_gl_input_poll(int* out) {
    if (g_xdpy) {
        while (XPending(g_xdpy)) {
            XEvent ev;
            XNextEvent(g_xdpy, &ev);
            if (ev.type == KeyPress) {
                KeySym ks = XLookupKeysym(&ev.xkey, 0);
                unsigned int kb = key_bit(ks);
                if (kb && !(g_keys & kb)) g_keys_pressed |= kb;
                g_keys |= kb;
            } else if (ev.type == KeyRelease) {
                // 自动重复：若紧接着同一时刻的 KeyPress，则忽略这次释放
                if (XEventsQueued(g_xdpy, QueuedAfterReading)) {
                    XEvent next;
                    XPeekEvent(g_xdpy, &next);
                    if (next.type == KeyPress && next.xkey.time == ev.xkey.time && next.xkey.keycode == ev.xkey.keycode)
                        continue;
                }
                KeySym ks = XLookupKeysym(&ev.xkey, 0);
                g_keys &= ~key_bit(ks);
            } else if (ev.type == ButtonPress) {
                if (ev.xbutton.button == Button4) g_wheel += 1;
                else if (ev.xbutton.button == Button5) g_wheel -= 1;
                else if (ev.xbutton.button == Button1) { g_buttons |= 1u; g_buttons_pressed |= 1u; }
                else if (ev.xbutton.button == Button3) { g_buttons |= 2u; g_buttons_pressed |= 2u; }
                else if (ev.xbutton.button == Button2) { g_buttons |= 4u; g_buttons_pressed |= 4u; }
            } else if (ev.type == ButtonRelease) {
                if (ev.xbutton.button == Button1) g_buttons &= ~1u;
                else if (ev.xbutton.button == Button3) g_buttons &= ~2u;
                else if (ev.xbutton.button == Button2) g_buttons &= ~4u;
            } else if (ev.type == MotionNotify) {
                if (g_capture) {
                    int cx = g_w / 2, cy = g_h / 2;
                    int dx = ev.xmotion.x - cx, dy = ev.xmotion.y - cy;
                    if (dx != 0 || dy != 0) {
                        g_mdx += dx; g_mdy += dy;
                        XWarpPointer(g_xdpy, None, g_xwin, 0, 0, 0, 0, cx, cy);
                        XFlush(g_xdpy);
                    }
                }
            } else if (ev.type == ClientMessage) {
                Atom wmDelete = XInternAtom(g_xdpy, "WM_DELETE_WINDOW", False);
                if ((Atom)ev.xclient.data.l[0] == wmDelete) g_should_close = 1;
            } else if (ev.type == DestroyNotify) {
                g_should_close = 1;
            }
        }
    }
    out[0] = (int)g_keys;
    out[1] = g_mdx;
    out[2] = g_mdy;
    out[3] = (int)g_buttons;
    out[4] = g_wheel;
    out[5] = g_should_close;
    out[6] = (int)g_keys_pressed;
    out[7] = (int)g_buttons_pressed;
    g_mdx = 0; g_mdy = 0; g_wheel = 0;
    g_keys_pressed = 0; g_buttons_pressed = 0;
}

const char* ls_gl_error(void) { return g_err; }

const char* ls_gl_renderer(void) {
    static char buf[256];
    const char* r = (const char*)glGetString(GL_RENDERER);
    const char* v = (const char*)glGetString(GL_VERSION);
    snprintf(buf, sizeof(buf), "%s ｜ %s", r ? r : "?", v ? v : "?");
    return buf;
}

int ls_gl_size_w(void) { return g_w; }
int ls_gl_size_h(void) { return g_h; }

int ls_gl_set_atlas(int layers, int w, int h, const unsigned char* data) {
    if (g_ctx == EGL_NO_CONTEXT) return gl_set_err("图形未初始化");
    if (layers < 1 || layers > 2048) return gl_set_err("贴图数组层数超出上限（1~2048）");
    glGenTextures(1, &g_texArray);
    glBindTexture(GL_TEXTURE_2D_ARRAY, g_texArray);
    glPixelStorei(GL_UNPACK_ALIGNMENT, 1);
    glTexImage3D(GL_TEXTURE_2D_ARRAY, 0, GL_RGBA8, w, h, layers, 0, GL_RGBA, GL_UNSIGNED_BYTE, data);
    glTexParameteri(GL_TEXTURE_2D_ARRAY, GL_TEXTURE_MIN_FILTER, GL_NEAREST);
    glTexParameteri(GL_TEXTURE_2D_ARRAY, GL_TEXTURE_MAG_FILTER, GL_NEAREST);
    glTexParameteri(GL_TEXTURE_2D_ARRAY, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
    glTexParameteri(GL_TEXTURE_2D_ARRAY, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);
    return 1;
}

int ls_gl_mesh_upload(int id, const float* verts, int nVerts, const unsigned int* idx, int nIdx) {
    if (id < 0) {
        for (int i = 0; i < MAX_MESH; i++) {
            if (!g_meshes[i].used) { id = i; break; }
        }
        if (id < 0) return -1;
        g_meshes[id].used = 1;
        glGenVertexArrays(1, &g_meshes[id].vao);
        glGenBuffers(1, &g_meshes[id].vbo);
        glGenBuffers(1, &g_meshes[id].ibo);
    }
    if (id < 0 || id >= MAX_MESH || !g_meshes[id].used) return -1;
    GLMesh* m = &g_meshes[id];
    m->nIdx = nIdx;
    glBindVertexArray(m->vao);
    glBindBuffer(GL_ARRAY_BUFFER, m->vbo);
    glBufferData(GL_ARRAY_BUFFER, (GLsizeiptr)(nVerts * 9 * sizeof(float)), verts, GL_STATIC_DRAW);
    glBindBuffer(GL_ELEMENT_ARRAY_BUFFER, m->ibo);
    glBufferData(GL_ELEMENT_ARRAY_BUFFER, (GLsizeiptr)(nIdx * sizeof(unsigned int)), idx, GL_STATIC_DRAW);
    glEnableVertexAttribArray(0);
    glVertexAttribPointer(0, 3, GL_FLOAT, GL_FALSE, 9*sizeof(float), (void*)0);
    glEnableVertexAttribArray(1);
    glVertexAttribPointer(1, 2, GL_FLOAT, GL_FALSE, 9*sizeof(float), (void*)(3*sizeof(float)));
    glEnableVertexAttribArray(2);
    glVertexAttribPointer(2, 1, GL_FLOAT, GL_FALSE, 9*sizeof(float), (void*)(5*sizeof(float)));
    glEnableVertexAttribArray(3);
    glVertexAttribPointer(3, 3, GL_FLOAT, GL_FALSE, 9*sizeof(float), (void*)(6*sizeof(float)));
    glBindVertexArray(0);
    return id;
}

void ls_gl_mesh_free(int id) {
    if (id < 0 || id >= MAX_MESH || !g_meshes[id].used) return;
    glDeleteVertexArrays(1, &g_meshes[id].vao);
    glDeleteBuffers(1, &g_meshes[id].vbo);
    glDeleteBuffers(1, &g_meshes[id].ibo);
    memset(&g_meshes[id], 0, sizeof(GLMesh));
}

int ls_gl_mesh_count(void) { return MAX_MESH; }

void ls_gl_begin_frame(void) {
    glBindFramebuffer(GL_FRAMEBUFFER, g_fbo);
    glViewport(0, 0, g_w, g_h);
    glDisable(GL_BLEND);
    glDisable(GL_CULL_FACE);
    glDepthMask(GL_TRUE);
    glClearColor(0.0f, 0.0f, 0.0f, 1.0f);
    glClear(GL_COLOR_BUFFER_BIT | GL_DEPTH_BUFFER_BIT);
}

void ls_gl_draw_sky(float topR, float topG, float topB,
                    float horR, float horG, float horB,
                    float sunX, float sunY, float sunZ,
                    float sunR, float sunG, float sunB,
                    float fwdX, float fwdY, float fwdZ,
                    float rightX, float rightY, float rightZ,
                    float upX, float upY, float upZ,
                    float tanHalf, float aspect) {
    glDisable(GL_DEPTH_TEST);
    glDepthMask(GL_FALSE);
    glUseProgram(g_progSky);
    glUniform3f(glGetUniformLocation(g_progSky, "uTop"), topR, topG, topB);
    glUniform3f(glGetUniformLocation(g_progSky, "uHorizon"), horR, horG, horB);
    glUniform3f(glGetUniformLocation(g_progSky, "uSunDir"), sunX, sunY, sunZ);
    glUniform3f(glGetUniformLocation(g_progSky, "uSunColor"), sunR, sunG, sunB);
    glUniform3f(glGetUniformLocation(g_progSky, "uFwd"), fwdX, fwdY, fwdZ);
    glUniform3f(glGetUniformLocation(g_progSky, "uRight"), rightX, rightY, rightZ);
    glUniform3f(glGetUniformLocation(g_progSky, "uUp"), upX, upY, upZ);
    glUniform1f(glGetUniformLocation(g_progSky, "uTanHalf"), tanHalf);
    glUniform1f(glGetUniformLocation(g_progSky, "uAspect"), aspect);
    glBindVertexArray(g_skyVao);
    glDrawArrays(GL_TRIANGLES, 0, 3);
    glBindVertexArray(0);
    glDepthMask(GL_TRUE);
    glEnable(GL_DEPTH_TEST);
}

void ls_gl_scene_begin(const float* vp, float camX, float camY, float camZ,
                       float fogR, float fogG, float fogB, float fogNear, float fogFar) {
    glUseProgram(g_progScene);
    glUniformMatrix4fv(glGetUniformLocation(g_progScene, "uVP"), 1, GL_FALSE, vp);
    glUniform3f(glGetUniformLocation(g_progScene, "uCam"), camX, camY, camZ);
    glUniform3f(glGetUniformLocation(g_progScene, "uFogColor"), fogR, fogG, fogB);
    glUniform2f(glGetUniformLocation(g_progScene, "uFog"), fogNear, fogFar);
    glActiveTexture(GL_TEXTURE0);
    glBindTexture(GL_TEXTURE_2D_ARRAY, g_texArray);
    glUniform1i(glGetUniformLocation(g_progScene, "uTex"), 0);
}

void ls_gl_draw_mesh(int id, float alphaCut, float alphaMul, int blend) {
    if (id < 0 || id >= MAX_MESH || !g_meshes[id].used || g_meshes[id].nIdx <= 0) return;
    glUseProgram(g_progScene);
    glUniform1f(glGetUniformLocation(g_progScene, "uAlphaCut"), alphaCut);
    glUniform1f(glGetUniformLocation(g_progScene, "uAlphaMul"), alphaMul);
    if (blend) {
        glEnable(GL_BLEND);
        glBlendFunc(GL_SRC_ALPHA, GL_ONE_MINUS_SRC_ALPHA);
        glDepthMask(GL_FALSE);
    } else {
        glDisable(GL_BLEND);
        glDepthMask(GL_TRUE);
    }
    glBindVertexArray(g_meshes[id].vao);
    glDrawElements(GL_TRIANGLES, g_meshes[id].nIdx, GL_UNSIGNED_INT, (void*)0);
    glBindVertexArray(0);
    glDepthMask(GL_TRUE);
    glDisable(GL_BLEND);
}


int ls_gl_skin_upload(int w, int h, const unsigned char* rgba) {
    if (g_ctx == EGL_NO_CONTEXT) { gl_set_err("图形未初始化"); return -1; }
    if (w <= 0 || h <= 0 || !rgba) return -1;
    if (g_skinCount >= 64) return -1;
    int idx = g_skinCount++;
    glGenTextures(1, &g_skins[idx]);
    glBindTexture(GL_TEXTURE_2D, g_skins[idx]);
    glPixelStorei(GL_UNPACK_ALIGNMENT, 1);
    glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA8, w, h, 0, GL_RGBA, GL_UNSIGNED_BYTE, rgba);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_NEAREST);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_NEAREST);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);
    return idx;
}

void ls_gl_draw_skin_mesh(int meshId, int skinIdx, const float* vp,
                          float camX, float camY, float camZ,
                          float fogR, float fogG, float fogB, float fogNear, float fogFar) {
    if (!g_progSkin) {
        g_progSkin = link_program(SKIN_VS, SKIN_FS);
        if (!g_progSkin) return;
    }
    if (skinIdx < 0 || skinIdx >= g_skinCount) return;
    if (meshId < 0 || meshId >= MAX_MESH || !g_meshes[meshId].used || g_meshes[meshId].nIdx <= 0) return;
    glUseProgram(g_progSkin);
    glUniformMatrix4fv(glGetUniformLocation(g_progSkin, "uVP"), 1, GL_FALSE, vp);
    glUniform3f(glGetUniformLocation(g_progSkin, "uCam"), camX, camY, camZ);
    glUniform3f(glGetUniformLocation(g_progSkin, "uFogColor"), fogR, fogG, fogB);
    glUniform2f(glGetUniformLocation(g_progSkin, "uFog"), fogNear, fogFar);
    glActiveTexture(GL_TEXTURE0);
    glBindTexture(GL_TEXTURE_2D, g_skins[skinIdx]);
    glUniform1i(glGetUniformLocation(g_progSkin, "uTex"), 0);
    glEnable(GL_DEPTH_TEST);
    glDepthMask(GL_TRUE);
    glDisable(GL_BLEND);
    glDisable(GL_CULL_FACE);
    glBindVertexArray(g_meshes[meshId].vao);
    glDrawElements(GL_TRIANGLES, g_meshes[meshId].nIdx, GL_UNSIGNED_INT, (void*)0);
    glBindVertexArray(0);
}

void ls_gl_end_frame(void) {
    glFinish();
}

// ---------- 选中方块线框 ----------
static const char* LINE_VS =
"#version 300 es\n"
"layout(location=0) in vec3 aPos;\n"
"uniform mat4 uVP;\n"
"void main(){ gl_Position = uVP * vec4(aPos, 1.0); }\n";
static const char* LINE_FS =
"#version 300 es\n"
"precision highp float;\n"
"uniform vec4 uColor;\n"
"out vec4 o;\n"
"void main(){ o = uColor; }\n";

static int line_init(void) {
    if (g_progLine) return 1;
    g_progLine = link_program(LINE_VS, LINE_FS);
    if (!g_progLine) return 0;
    glGenVertexArrays(1, &g_lineVao); glBindVertexArray(g_lineVao);
    glGenBuffers(1, &g_lineVbo); glBindBuffer(GL_ARRAY_BUFFER, g_lineVbo);
    glBufferData(GL_ARRAY_BUFFER, 24 * 3 * sizeof(float), NULL, GL_DYNAMIC_DRAW);
    glEnableVertexAttribArray(0);
    glVertexAttribPointer(0, 3, GL_FLOAT, GL_FALSE, 3 * sizeof(float), (void*)0);
    glBindVertexArray(0);
    return 1;
}

void ls_gl_draw_box(const float* vp, float x0, float y0, float z0,
                    float x1, float y1, float z1, float r, float g, float b, float a) {
    if (!line_init()) return;
    const float e = 0.004f;
    float X0 = x0 - e, Y0 = y0 - e, Z0 = z0 - e, X1 = x1 + e, Y1 = y1 + e, Z1 = z1 + e;
    float v[24 * 3] = {
        X0,Y0,Z0, X1,Y0,Z0,  X1,Y0,Z0, X1,Y0,Z1,  X1,Y0,Z1, X0,Y0,Z1,  X0,Y0,Z1, X0,Y0,Z0,
        X0,Y1,Z0, X1,Y1,Z0,  X1,Y1,Z0, X1,Y1,Z1,  X1,Y1,Z1, X0,Y1,Z1,  X0,Y1,Z1, X0,Y1,Z0,
        X0,Y0,Z0, X0,Y1,Z0,  X1,Y0,Z0, X1,Y1,Z0,  X1,Y0,Z1, X1,Y1,Z1,  X0,Y0,Z1, X0,Y1,Z1
    };
    glEnable(GL_DEPTH_TEST); glDepthMask(GL_TRUE); glDisable(GL_CULL_FACE);
    if (a < 0.999f) { glEnable(GL_BLEND); glBlendFunc(GL_SRC_ALPHA, GL_ONE_MINUS_SRC_ALPHA); }
    else glDisable(GL_BLEND);
    glUseProgram(g_progLine);
    glUniformMatrix4fv(glGetUniformLocation(g_progLine, "uVP"), 1, GL_FALSE, vp);
    glUniform4f(glGetUniformLocation(g_progLine, "uColor"), r, g, b, a);
    glBindVertexArray(g_lineVao);
    glBindBuffer(GL_ARRAY_BUFFER, g_lineVbo);
    glBufferSubData(GL_ARRAY_BUFFER, 0, sizeof(v), v);
    glLineWidth(2.0f);
    glDrawArrays(GL_LINES, 0, 24);
    glLineWidth(1.0f);
    glBindVertexArray(0);
    glDisable(GL_BLEND);
}

// ---------- 二维 HUD 叠加层 ----------
static const char* HUD_VS =
"#version 300 es\n"
"layout(location=0) in vec2 aPos;\n"
"out vec2 vUV;\n"
"void main(){ vUV = aPos * 0.5 + 0.5; gl_Position = vec4(aPos, 0.0, 1.0); }\n";
static const char* HUD_FS =
"#version 300 es\n"
"precision highp float;\n"
"uniform sampler2D uTex;\n"
"in vec2 vUV;\n"
"out vec4 o;\n"
"void main(){ o = texture(uTex, vec2(vUV.x, 1.0 - vUV.y)); }\n";

static int hud_init(void) {
    if (g_progHud) return 1;
    g_progHud = link_program(HUD_VS, HUD_FS);
    if (!g_progHud) return 0;
    float tri[12] = { -1.f,-1.f, 3.f,-1.f, -1.f,3.f, 0,0,0,0,0,0 };
    glGenVertexArrays(1, &g_hudVao); glBindVertexArray(g_hudVao);
    glGenBuffers(1, &g_hudVbo); glBindBuffer(GL_ARRAY_BUFFER, g_hudVbo);
    glBufferData(GL_ARRAY_BUFFER, 6 * 2 * sizeof(float), tri, GL_STATIC_DRAW);
    glEnableVertexAttribArray(0);
    glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 2 * sizeof(float), (void*)0);
    glBindVertexArray(0);
    glGenTextures(1, &g_hudTex); glBindTexture(GL_TEXTURE_2D, g_hudTex);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_NEAREST);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_NEAREST);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
    glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);
    return 1;
}

int ls_gl_hud_upload(int w, int h, const unsigned char* rgba) {
    if (!hud_init()) return 0;
    if (w < 1 || h < 1 || w > 4096 || h > 4096) return gl_set_err("HUD 尺寸超出范围");
    glBindTexture(GL_TEXTURE_2D, g_hudTex);
    glPixelStorei(GL_UNPACK_ALIGNMENT, 1);
    glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA8, w, h, 0, GL_RGBA, GL_UNSIGNED_BYTE, rgba);
    g_hudW = w; g_hudH = h; g_hudHas = 1;
    return 1;
}

void ls_gl_hud_clear(void) { g_hudHas = 0; }

void ls_gl_draw_hud(void) {
    if (!g_hudHas || !g_progHud) return;
    glDisable(GL_DEPTH_TEST);
    glDepthMask(GL_FALSE);
    glDisable(GL_CULL_FACE);
    glEnable(GL_BLEND);
    glBlendFunc(GL_SRC_ALPHA, GL_ONE_MINUS_SRC_ALPHA);
    glUseProgram(g_progHud);
    glActiveTexture(GL_TEXTURE0);
    glBindTexture(GL_TEXTURE_2D, g_hudTex);
    glUniform1i(glGetUniformLocation(g_progHud, "uTex"), 0);
    glBindVertexArray(g_hudVao);
    glDrawArrays(GL_TRIANGLES, 0, 3);
    glBindVertexArray(0);
    glDisable(GL_BLEND);
    glDepthMask(GL_TRUE);
    glEnable(GL_DEPTH_TEST);
}

unsigned char* ls_gl_read_pixels(int* outW, int* outH) {
    *outW = g_w; *outH = g_h;
    unsigned char* buf = (unsigned char*)malloc((size_t)g_w * g_h * 4);
    if (!buf) return NULL;
    glBindFramebuffer(GL_FRAMEBUFFER, g_fbo);
    glPixelStorei(GL_PACK_ALIGNMENT, 1);
    glReadPixels(0, 0, g_w, g_h, GL_RGBA, GL_UNSIGNED_BYTE, buf);
    return buf;
}

void ls_gl_free_pixels(unsigned char* p) { free(p); }

void ls_gl_shutdown(void) {
    for (int i = 0; i < MAX_MESH; i++) if (g_meshes[i].used) ls_gl_mesh_free(i);
    if (g_ctx != EGL_NO_CONTEXT) {
        eglMakeCurrent(g_dpy, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
        eglDestroyContext(g_dpy, g_ctx);
        g_ctx = EGL_NO_CONTEXT;
    }
    if (g_surf != EGL_NO_SURFACE) { eglDestroySurface(g_dpy, g_surf); g_surf = EGL_NO_SURFACE; }
    if (g_dpy != EGL_NO_DISPLAY) { eglTerminate(g_dpy); g_dpy = EGL_NO_DISPLAY; }
    g_progScene = g_progSky = g_progLine = g_progHud = g_progSkin = 0;
    g_skinCount = 0;
    g_hudHas = 0;
    if (g_capture) { g_capture = 0; }
    if (g_xdpy && g_xwin) {
        XUngrabPointer(g_xdpy, CurrentTime);
        XDestroyWindow(g_xdpy, g_xwin);
        XFlush(g_xdpy);
    }
    g_xwin = 0;
    if (g_xdpy) { XCloseDisplay(g_xdpy); g_xdpy = NULL; }
    g_windowed = 0;
}
*/
import "C"

import (
	"fmt"
	"runtime"
	"unsafe"
)

func glAvailable() bool { return true }

func glInit(w, h int) error {
	runtime.LockOSThread() // EGL/OpenGL 上下文绑定到当前系统线程
	if C.ls_gl_init(C.int(w), C.int(h)) == 0 {
		return fmt.Errorf("%s", C.GoString(C.ls_gl_error()))
	}
	return nil
}

func glRenderer() string  { return C.GoString(C.ls_gl_renderer()) }
func glErrorText() string { return C.GoString(C.ls_gl_error()) }

func glUploadAtlas(data []byte, w, h, layers int) error {
	if len(data) < w*h*4*layers {
		return fmt.Errorf("图集数据长度不足")
	}
	if C.ls_gl_set_atlas(C.int(layers), C.int(w), C.int(h), (*C.uchar)(unsafe.Pointer(&data[0]))) == 0 {
		return fmt.Errorf("%s", glErrorText())
	}
	return nil
}

func glMeshUpload(id int, verts []float32, idx []uint32) int {
	if len(verts) == 0 || len(idx) == 0 {
		if id >= 0 {
			glMeshFree(id)
		}
		return -1
	}
	return int(C.ls_gl_mesh_upload(C.int(id), (*C.float)(unsafe.Pointer(&verts[0])), C.int(len(verts)/9),
		(*C.uint)(unsafe.Pointer(&idx[0])), C.int(len(idx))))
}

func glMeshFree(id int) {
	if id >= 0 {
		C.ls_gl_mesh_free(C.int(id))
	}
}

func glBeginFrame() { C.ls_gl_begin_frame() }
func glEndFrame()   { C.ls_gl_end_frame() }
func glSceneBegin(vp []float32, cx, cy, cz, fr, fg, fb, fn, ff float32) {
	C.ls_gl_scene_begin((*C.float)(unsafe.Pointer(&vp[0])), C.float(cx), C.float(cy), C.float(cz),
		C.float(fr), C.float(fg), C.float(fb), C.float(fn), C.float(ff))
}
func glDrawMesh(id int, alphaCut, alphaMul float32, blend bool) {
	b := C.int(0)
	if blend {
		b = 1
	}
	C.ls_gl_draw_mesh(C.int(id), C.float(alphaCut), C.float(alphaMul), b)
}
func glDrawSky(top, hor, sunDir, sunColor, fwd, right, up [3]float32, tanHalf, aspect float32) {
	C.ls_gl_draw_sky(C.float(top[0]), C.float(top[1]), C.float(top[2]),
		C.float(hor[0]), C.float(hor[1]), C.float(hor[2]),
		C.float(sunDir[0]), C.float(sunDir[1]), C.float(sunDir[2]),
		C.float(sunColor[0]), C.float(sunColor[1]), C.float(sunColor[2]),
		C.float(fwd[0]), C.float(fwd[1]), C.float(fwd[2]),
		C.float(right[0]), C.float(right[1]), C.float(right[2]),
		C.float(up[0]), C.float(up[1]), C.float(up[2]),
		C.float(tanHalf), C.float(aspect))
}

func glSkinUpload(rgba []byte, w, h int) int {
	if len(rgba) < w*h*4 {
		return -1
	}
	return int(C.ls_gl_skin_upload(C.int(w), C.int(h), (*C.uchar)(unsafe.Pointer(&rgba[0]))))
}

func glDrawSkinMesh(meshID, skinIdx int, vp []float32, cx, cy, cz, fr, fg, fb, fn, ff float32) {
	if skinIdx < 0 || len(vp) < 16 {
		return
	}
	C.ls_gl_draw_skin_mesh(C.int(meshID), C.int(skinIdx), (*C.float)(unsafe.Pointer(&vp[0])),
		C.float(cx), C.float(cy), C.float(cz), C.float(fr), C.float(fg), C.float(fb), C.float(fn), C.float(ff))
}

func glReadPixels() []byte {
	var w, h C.int
	p := C.ls_gl_read_pixels(&w, &h)
	if p == nil {
		return nil
	}
	n := int(w) * int(h) * 4
	b := C.GoBytes(unsafe.Pointer(p), C.int(n))
	C.ls_gl_free_pixels(p)
	return b
}
func glShutdown() { C.ls_gl_shutdown() }

// ---------- 窗口、输入与 HUD 的 Go 封装 ----------

func glInitWindow(w, h int, title string) error {
	runtime.LockOSThread()
	ct := C.CString(title)
	defer C.free(unsafe.Pointer(ct))
	if C.ls_gl_init_window(C.int(w), C.int(h), ct) == 0 {
		return fmt.Errorf("%s", glErrorText())
	}
	return nil
}

func glPresent()                { C.ls_gl_present() }
func glWindowClose()            { C.ls_gl_window_close() }
func glWindowShouldClose() bool { return C.ls_gl_window_should_close() != 0 }
func glSetWindowTitle(s string) {
	ct := C.CString(s)
	defer C.free(unsafe.Pointer(ct))
	C.ls_gl_set_window_title(ct)
}
func glSetMouseCapture(on bool) {
	v := C.int(0)
	if on {
		v = 1
	}
	C.ls_gl_set_mouse_capture(v)
}

type GLInput struct {
	Keys    uint32
	DX, DY  int
	Buttons uint32
	Wheel   int
	Closed  bool
	// 自上次轮询以来新按下的键/鼠标键（锁存，短按也不会丢）
	PressedKeys    uint32
	PressedButtons uint32
}

func glPollInput() GLInput {
	var out [8]C.int
	C.ls_gl_input_poll(&out[0])
	return GLInput{
		Keys: uint32(out[0]), DX: int(out[1]), DY: int(out[2]),
		Buttons: uint32(out[3]), Wheel: int(out[4]), Closed: out[5] != 0,
		PressedKeys: uint32(out[6]), PressedButtons: uint32(out[7]),
	}
}

func glDrawBox(vp []float32, x0, y0, z0, x1, y1, z1, r, g, b, a float32) {
	C.ls_gl_draw_box((*C.float)(unsafe.Pointer(&vp[0])), C.float(x0), C.float(y0), C.float(z0),
		C.float(x1), C.float(y1), C.float(z1), C.float(r), C.float(g), C.float(b), C.float(a))
}

func glHudUpload(w, h int, rgba []byte) error {
	if len(rgba) < w*h*4 {
		return fmt.Errorf("HUD 像素数据长度不足")
	}
	if C.ls_gl_hud_upload(C.int(w), C.int(h), (*C.uchar)(unsafe.Pointer(&rgba[0]))) == 0 {
		return fmt.Errorf("%s", glErrorText())
	}
	return nil
}

func glDrawHud()  { C.ls_gl_draw_hud() }
func glHudClear() { C.ls_gl_hud_clear() }
