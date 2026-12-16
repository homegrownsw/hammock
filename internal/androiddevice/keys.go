package androiddevice

// Android keycodes (android.view.KeyEvent) Hammock sends.
const (
	KeyHome       = 3
	KeyBack       = 4
	KeyDpadUp     = 19
	KeyDpadDown   = 20
	KeyDpadLeft   = 21
	KeyDpadRight  = 22
	KeyDpadCenter = 23
	KeyVolumeUp   = 24
	KeyVolumeDown = 25
	KeyPower      = 26
	KeyTab        = 61
	KeySpace      = 62
	KeyEnter      = 66
	KeyDel        = 67 // Backspace
	KeyPageUp     = 92
	KeyPageDown   = 93
	KeyEscape     = 111
	KeyForwardDel = 112
	KeyMoveHome   = 122
	KeyMoveEnd    = 123
	KeyMute       = 164
	KeyPlayPause  = 85
	KeyAppSwitch  = 187
	KeyPaste      = 279
)

// Buttons are a device's buttons, by sim_press_button's and device_press_button's names.
var Buttons = map[string]int{
	"back": KeyBack, "home": KeyHome, "recents": KeyAppSwitch, "power": KeyPower, "lock": KeyPower,
	"volume_up": KeyVolumeUp, "volume_down": KeyVolumeDown,
}

// Remote is an Android TV remote's buttons, by sim_remote's names (as for
// an Android TV emulator: menu is Back).
var Remote = map[string]int{
	"up": KeyDpadUp, "down": KeyDpadDown, "left": KeyDpadLeft, "right": KeyDpadRight, "select": KeyDpadCenter,
	"menu": KeyBack, "home": KeyHome, "play_pause": KeyPlayPause, "volume_up": KeyVolumeUp,
	"volume_down": KeyVolumeDown, "mute": KeyMute,
}

// UsageKeycode is the Android keycode for a HID keyboard usage (what the
// Mac sends for a key), and whether there is one. Escape is Back, as in an
// emulator's pane.
func UsageKeycode(usage int) (int, bool) {
	switch {
	case usage >= 4 && usage <= 29: // a–z
		return 29 + usage - 4, true
	case usage >= 30 && usage <= 38: // 1–9
		return 8 + usage - 30, true
	case usage == 39: // 0
		return 7, true
	}
	k, ok := map[int]int{40: KeyEnter, 41: KeyBack, 42: KeyDel, 43: KeyTab, 44: KeySpace, 74: KeyMoveHome, 75: KeyPageUp,
		76: KeyForwardDel, 77: KeyMoveEnd, 78: KeyPageDown, 79: KeyDpadRight, 80: KeyDpadLeft, 81: KeyDpadDown, 82: KeyDpadUp}[usage]
	return k, ok
}
