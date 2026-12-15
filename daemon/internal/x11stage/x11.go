package x11stage

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

// Display abstracts screen capture and input injection for an X11 server.
type Display interface {
	Capture() (*image.RGBA, int, int, error)
	MouseEvent(ev InputMouse) error
	KeyboardEvent(ev InputKeyboard) error
	Close() error
}

// InputMouse matches the agent-browser and botstage mouse input message schema.
type InputMouse struct {
	EventType  string `json:"eventType"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	Button     string `json:"button,omitempty"`
	ClickCount int    `json:"clickCount,omitempty"`
	DeltaX     int    `json:"deltaX,omitempty"`
	DeltaY     int    `json:"deltaY,omitempty"`
	Modifiers  int    `json:"modifiers,omitempty"`
}

// InputKeyboard matches the agent-browser and botstage keyboard input message schema.
type InputKeyboard struct {
	EventType string `json:"eventType"`
	Key       string `json:"key,omitempty"`
	Code      string `json:"code,omitempty"`
	Text      string `json:"text,omitempty"`
	Modifiers int    `json:"modifiers,omitempty"`
}

type keyMapping struct {
	code  xproto.Keycode
	shift bool
}

// X11Display connects to a live X11 display using pure-Go X11 protocol sockets (no CGo).
type X11Display struct {
	mu          sync.Mutex
	conn        *xgb.Conn
	root        xproto.Window
	width       uint16
	height      uint16
	minKeycode  xproto.Keycode
	maxKeycode  xproto.Keycode
	keysymMap   map[xproto.Keysym]keyMapping
	scratchCode xproto.Keycode
	shiftCode   xproto.Keycode
	hasXTest    bool
	frameBuf    *image.RGBA
	lastRaw     []byte
	lastRawW    int
	lastRawH    int
	closed      bool
}

// OpenX11Display opens a connection to the named X11 display (for example ":99").
func OpenX11Display(displayName string) (*X11Display, error) {
	conn, err := xgb.NewConnDisplay(displayName)
	if err != nil {
		return nil, fmt.Errorf("connect x11 display %q: %w", displayName, err)
	}
	setup := xproto.Setup(conn)
	if len(setup.Roots) == 0 {
		conn.Close()
		return nil, errors.New("x11 server reports no screens")
	}
	screen := setup.DefaultScreen(conn)
	hasXTest := false
	if err := xtest.Init(conn); err == nil {
		if _, vErr := xtest.GetVersion(conn, 2, 2).Reply(); vErr == nil {
			hasXTest = true
		}
	}

	d := &X11Display{
		conn:       conn,
		root:       screen.Root,
		width:      screen.WidthInPixels,
		height:     screen.HeightInPixels,
		minKeycode: setup.MinKeycode,
		maxKeycode: setup.MaxKeycode,
		keysymMap:  make(map[xproto.Keysym]keyMapping),
		hasXTest:   hasXTest,
	}
	d.refreshKeymapLocked()
	return d, nil
}

// Capture grabs the root window via X11 GetImage and returns a freshly populated RGBA image.
func (d *X11Display) Capture() (*image.RGBA, int, int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, 0, 0, errors.New("x11 display closed")
	}
	geom, err := xproto.GetGeometry(d.conn, xproto.Drawable(d.root)).Reply()
	if err != nil {
		return nil, 0, 0, fmt.Errorf("x11 geometry: %w", err)
	}
	w, h := int(geom.Width), int(geom.Height)
	if w <= 0 || h <= 0 {
		return nil, 0, 0, errors.New("x11 root window has empty geometry")
	}
	d.width, d.height = geom.Width, geom.Height

	reply, err := xproto.GetImage(
		d.conn,
		xproto.ImageFormatZPixmap,
		xproto.Drawable(d.root),
		0, 0,
		geom.Width, geom.Height,
		0xffffffff,
	).Reply()
	if err != nil {
		return nil, 0, 0, fmt.Errorf("x11 getimage: %w", err)
	}

	if d.frameBuf == nil || d.frameBuf.Bounds().Dx() != w || d.frameBuf.Bounds().Dy() != h {
		d.frameBuf = image.NewRGBA(image.Rect(0, 0, w, h))
		d.lastRaw = nil
	}
	src := reply.Data
	// Skip the per-pixel BGRX-to-RGBA conversion when X11 returns identical raw pixels.
	if d.lastRawW == w && d.lastRawH == h && len(d.lastRaw) == len(src) && bytes.Equal(d.lastRaw, src) {
		return d.frameBuf, w, h, nil
	}
	dst := d.frameBuf.Pix
	pixels := w * h
	if len(src) >= pixels*4 {
		// ZPixmap 24/32-bit little-endian X11 layout is BGRX.
		for i := 0; i < pixels*4; i += 4 {
			dst[i] = src[i+2]
			dst[i+1] = src[i+1]
			dst[i+2] = src[i]
			dst[i+3] = 0xff
		}
	} else if len(src) >= pixels*3 {
		for s, o := 0, 0; o < pixels*4; s, o = s+3, o+4 {
			dst[o] = src[s+2]
			dst[o+1] = src[s+1]
			dst[o+2] = src[s]
			dst[o+3] = 0xff
		}
	} else {
		return nil, 0, 0, fmt.Errorf("unexpected x11 image byte count %d for %dx%d", len(src), w, h)
	}
	if cap(d.lastRaw) < len(src) {
		d.lastRaw = make([]byte, len(src))
	} else {
		d.lastRaw = d.lastRaw[:len(src)]
	}
	copy(d.lastRaw, src)
	d.lastRawW, d.lastRawH = w, h
	return d.frameBuf, w, h, nil
}

// MouseEvent injects pointer motion, button press/release, or scroll wheel events through XTEST.
func (d *X11Display) MouseEvent(ev InputMouse) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || !d.hasXTest {
		return nil
	}
	x := clampInt16(ev.X, int(d.width)-1)
	y := clampInt16(ev.Y, int(d.height)-1)

	switch ev.EventType {
	case "mouseMoved":
		return xtest.FakeInputChecked(d.conn, xproto.MotionNotify, 0, 0, d.root, x, y, 0).Check()
	case "mousePressed":
		_ = xtest.FakeInput(d.conn, xproto.MotionNotify, 0, 0, d.root, x, y, 0)
		return xtest.FakeInputChecked(d.conn, xproto.ButtonPress, mouseButtonCode(ev.Button), 0, d.root, 0, 0, 0).Check()
	case "mouseReleased":
		_ = xtest.FakeInput(d.conn, xproto.MotionNotify, 0, 0, d.root, x, y, 0)
		return xtest.FakeInputChecked(d.conn, xproto.ButtonRelease, mouseButtonCode(ev.Button), 0, d.root, 0, 0, 0).Check()
	case "mouseWheel":
		_ = xtest.FakeInput(d.conn, xproto.MotionNotify, 0, 0, d.root, x, y, 0)
		if ev.DeltaY != 0 {
			btn := byte(5)
			if ev.DeltaY < 0 {
				btn = 4
			}
			steps := wheelSteps(ev.DeltaY)
			for i := 0; i < steps; i++ {
				_ = xtest.FakeInput(d.conn, xproto.ButtonPress, btn, 0, d.root, 0, 0, 0)
				_ = xtest.FakeInput(d.conn, xproto.ButtonRelease, btn, 0, d.root, 0, 0, 0)
			}
		}
		if ev.DeltaX != 0 {
			btn := byte(7)
			if ev.DeltaX < 0 {
				btn = 6
			}
			steps := wheelSteps(ev.DeltaX)
			for i := 0; i < steps; i++ {
				_ = xtest.FakeInput(d.conn, xproto.ButtonPress, btn, 0, d.root, 0, 0, 0)
				_ = xtest.FakeInput(d.conn, xproto.ButtonRelease, btn, 0, d.root, 0, 0, 0)
			}
		}
		d.conn.Sync()
		return nil
	default:
		return nil
	}
}

// KeyboardEvent injects key presses, releases, and typed character events through XTEST.
func (d *X11Display) KeyboardEvent(ev InputKeyboard) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || !d.hasXTest {
		return nil
	}

	if ev.EventType == "char" && ev.Text != "" {
		for _, r := range ev.Text {
			sym := runeToKeysym(r)
			if sym == 0 {
				continue
			}
			d.tapKeysymLocked(sym)
		}
		d.conn.Sync()
		return nil
	}

	sym := webKeyToKeysym(ev.Key, ev.Code, ev.Text)
	if sym == 0 {
		return nil
	}
	mapping, ok := d.keysymMap[sym]
	if !ok {
		if ev.EventType == "keyDown" {
			d.tapKeysymLocked(sym)
			d.conn.Sync()
		}
		return nil
	}

	switch ev.EventType {
	case "keyDown":
		// Shift is already carried when the user holds Shift physically (modifier bit 8).
		needShift := mapping.shift && (ev.Modifiers&8) == 0 && d.shiftCode != 0
		if needShift {
			_ = xtest.FakeInput(d.conn, xproto.KeyPress, byte(d.shiftCode), 0, d.root, 0, 0, 0)
		}
		err := xtest.FakeInputChecked(d.conn, xproto.KeyPress, byte(mapping.code), 0, d.root, 0, 0, 0).Check()
		if needShift {
			_ = xtest.FakeInput(d.conn, xproto.KeyRelease, byte(d.shiftCode), 0, d.root, 0, 0, 0)
		}
		return err
	case "keyUp":
		return xtest.FakeInputChecked(d.conn, xproto.KeyRelease, byte(mapping.code), 0, d.root, 0, 0, 0).Check()
	default:
		return nil
	}
}

// Close closes the underlying X11 protocol socket.
func (d *X11Display) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil
	}
	d.closed = true
	d.conn.Close()
	return nil
}

func (d *X11Display) refreshKeymapLocked() {
	count := byte(d.maxKeycode - d.minKeycode + 1)
	reply, err := xproto.GetKeyboardMapping(d.conn, d.minKeycode, count).Reply()
	if err != nil || reply.KeysymsPerKeycode == 0 {
		return
	}
	per := int(reply.KeysymsPerKeycode)
	clear(d.keysymMap)
	d.scratchCode = 0
	for i := 0; i < int(count); i++ {
		code := d.minKeycode + xproto.Keycode(i)
		base := i * per
		if base >= len(reply.Keysyms) {
			break
		}
		unshifted := reply.Keysyms[base]
		var shifted xproto.Keysym
		if per > 1 && base+1 < len(reply.Keysyms) {
			shifted = reply.Keysyms[base+1]
		}
		if unshifted == 0 && shifted == 0 && d.scratchCode == 0 {
			d.scratchCode = code
			continue
		}
		if unshifted != 0 {
			if _, exists := d.keysymMap[unshifted]; !exists {
				d.keysymMap[unshifted] = keyMapping{code: code, shift: false}
			}
			if unshifted == ksShiftL && d.shiftCode == 0 {
				d.shiftCode = code
			}
		}
		if shifted != 0 && shifted != unshifted {
			if _, exists := d.keysymMap[shifted]; !exists {
				d.keysymMap[shifted] = keyMapping{code: code, shift: true}
			}
		}
	}
	if d.scratchCode == 0 {
		d.scratchCode = d.maxKeycode
	}
}

func (d *X11Display) tapKeysymLocked(sym xproto.Keysym) {
	if mapping, ok := d.keysymMap[sym]; ok {
		if mapping.shift && d.shiftCode != 0 {
			_ = xtest.FakeInput(d.conn, xproto.KeyPress, byte(d.shiftCode), 0, d.root, 0, 0, 0)
		}
		_ = xtest.FakeInput(d.conn, xproto.KeyPress, byte(mapping.code), 0, d.root, 0, 0, 0)
		_ = xtest.FakeInput(d.conn, xproto.KeyRelease, byte(mapping.code), 0, d.root, 0, 0, 0)
		if mapping.shift && d.shiftCode != 0 {
			_ = xtest.FakeInput(d.conn, xproto.KeyRelease, byte(d.shiftCode), 0, d.root, 0, 0, 0)
		}
		return
	}
	if d.scratchCode == 0 {
		return
	}
	// Temporarily bind an unused keycode so Unicode symbols work inside isolated Xvfb displays.
	_ = xproto.ChangeKeyboardMappingChecked(d.conn, 1, d.scratchCode, 1, []xproto.Keysym{sym}).Check()
	_ = xtest.FakeInput(d.conn, xproto.KeyPress, byte(d.scratchCode), 0, d.root, 0, 0, 0)
	_ = xtest.FakeInput(d.conn, xproto.KeyRelease, byte(d.scratchCode), 0, d.root, 0, 0, 0)
	_ = xproto.ChangeKeyboardMappingChecked(d.conn, 1, d.scratchCode, 1, []xproto.Keysym{0}).Check()
}

func mouseButtonCode(button string) byte {
	switch button {
	case "middle":
		return 2
	case "right":
		return 3
	default:
		return 1
	}
}

func wheelSteps(delta int) int {
	if delta < 0 {
		delta = -delta
	}
	steps := (delta + 99) / 100
	if steps < 1 {
		steps = 1
	}
	if steps > 6 {
		steps = 6
	}
	return steps
}

func clampInt16(value, maxVal int) int16 {
	if value < 0 {
		return 0
	}
	if maxVal >= 0 && value > maxVal {
		value = maxVal
	}
	if value > 32767 {
		return 32767
	}
	return int16(value)
}
