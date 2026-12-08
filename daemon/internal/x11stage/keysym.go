// Package x11stage streams frames from an X11 display and injects mouse and keyboard input
// over a loopback WebSocket compatible with the agent-browser live stream protocol.
package x11stage

import (
	"unicode/utf8"

	"github.com/jezek/xgb/xproto"
)

// Common X11 KeySym constants from <X11/keysymdef.h>.
const (
	ksBackSpace   xproto.Keysym = 0xff08
	ksTab         xproto.Keysym = 0xff09
	ksReturn      xproto.Keysym = 0xff0d
	ksPause       xproto.Keysym = 0xff13
	ksScrollLock  xproto.Keysym = 0xff14
	ksEscape      xproto.Keysym = 0xff1b
	ksDelete      xproto.Keysym = 0xffff
	ksHome        xproto.Keysym = 0xff50
	ksLeft        xproto.Keysym = 0xff51
	ksUp          xproto.Keysym = 0xff52
	ksRight       xproto.Keysym = 0xff53
	ksDown        xproto.Keysym = 0xff54
	ksPageUp      xproto.Keysym = 0xff55
	ksPageDown    xproto.Keysym = 0xff56
	ksEnd         xproto.Keysym = 0xff57
	ksInsert      xproto.Keysym = 0xff63
	ksMenu        xproto.Keysym = 0xff67
	ksNumLock     xproto.Keysym = 0xff7f
	ksF1          xproto.Keysym = 0xffbe
	ksShiftL      xproto.Keysym = 0xffe1
	ksShiftR      xproto.Keysym = 0xffe2
	ksControlL    xproto.Keysym = 0xffe3
	ksControlR    xproto.Keysym = 0xffe4
	ksCapsLock    xproto.Keysym = 0xffe5
	ksMetaL       xproto.Keysym = 0xffe7
	ksAltL        xproto.Keysym = 0xffe9
	ksAltR        xproto.Keysym = 0xffea
	ksSuperL      xproto.Keysym = 0xffeb
	ksSuperR      xproto.Keysym = 0xffec
	ksSpace       xproto.Keysym = 0x0020
	ksISO_LeftTab xproto.Keysym = 0xfe20
)

var namedKeySyms = map[string]xproto.Keysym{
	"Backspace":    ksBackSpace,
	"Tab":          ksTab,
	"Enter":        ksReturn,
	"Return":       ksReturn,
	"Escape":       ksEscape,
	"Esc":          ksEscape,
	"Delete":       ksDelete,
	"Del":          ksDelete,
	"Insert":       ksInsert,
	"Home":         ksHome,
	"End":          ksEnd,
	"PageUp":       ksPageUp,
	"PageDown":     ksPageDown,
	"ArrowLeft":    ksLeft,
	"Left":         ksLeft,
	"ArrowUp":      ksUp,
	"Up":           ksUp,
	"ArrowRight":   ksRight,
	"Right":        ksRight,
	"ArrowDown":    ksDown,
	"Down":         ksDown,
	"Pause":        ksPause,
	"ScrollLock":   ksScrollLock,
	"NumLock":      ksNumLock,
	"CapsLock":     ksCapsLock,
	"ContextMenu":  ksMenu,
	" ":            ksSpace,
	"Space":        ksSpace,
	"Spacebar":     ksSpace,
	"Shift":        ksShiftL,
	"ShiftLeft":    ksShiftL,
	"ShiftRight":   ksShiftR,
	"Control":      ksControlL,
	"ControlLeft":  ksControlL,
	"ControlRight": ksControlR,
	"Alt":          ksAltL,
	"AltLeft":      ksAltL,
	"AltRight":     ksAltR,
	"AltGraph":     ksAltR,
	"Meta":         ksSuperL,
	"MetaLeft":     ksSuperL,
	"MetaRight":    ksSuperR,
	"OS":           ksSuperL,
	"Super":        ksSuperL,
	"F1":           ksF1 + 0,
	"F2":           ksF1 + 1,
	"F3":           ksF1 + 2,
	"F4":           ksF1 + 3,
	"F5":           ksF1 + 4,
	"F6":           ksF1 + 5,
	"F7":           ksF1 + 6,
	"F8":           ksF1 + 7,
	"F9":           ksF1 + 8,
	"F10":          ksF1 + 9,
	"F11":          ksF1 + 10,
	"F12":          ksF1 + 11,
}

// webKeyToKeysym converts a DOM KeyboardEvent key/code/text triple into an X11 KeySym.
func webKeyToKeysym(key, code, text string) xproto.Keysym {
	if code != "" {
		switch code {
		case "ShiftRight", "ControlRight", "AltRight", "MetaRight":
			if sym, ok := namedKeySyms[code]; ok {
				return sym
			}
		}
	}
	if sym, ok := namedKeySyms[key]; ok {
		return sym
	}
	if sym, ok := namedKeySyms[code]; ok {
		return sym
	}
	sample := key
	if utf8.RuneCountInString(sample) != 1 && utf8.RuneCountInString(text) == 1 {
		sample = text
	}
	if r, size := utf8.DecodeRuneInString(sample); size > 0 && size == len(sample) {
		return runeToKeysym(r)
	}
	return 0
}

// runeToKeysym maps a single Unicode code point to its X11 KeySym value.
func runeToKeysym(r rune) xproto.Keysym {
	if r >= 0x20 && r <= 0x7e {
		return xproto.Keysym(r)
	}
	if r >= 0xa0 && r <= 0xff {
		return xproto.Keysym(r)
	}
	if r > 0xff && r <= 0x10ffff {
		return xproto.Keysym(0x01000000 | uint32(r))
	}
	return 0
}
