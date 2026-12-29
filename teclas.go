package main

// tecla é a posição física. Assim quem decide o caractere é o layout do
// PC controlado (ABNT2, US...), como se o teclado estivesse ligado nele.
type tecla struct {
	evdev uint32 // Linux
	scan  uint16 // Windows (set 1)
	ext   bool   // prefixo E0
}

var teclas = map[string]tecla{}

func init() {
	// Até o código 88, evdev e o scan code set 1 são iguais.
	iguais := map[string]uint32{
		"Escape": 1, "Digit1": 2, "Digit2": 3, "Digit3": 4, "Digit4": 5, "Digit5": 6, "Digit6": 7, "Digit7": 8,
		"Digit8": 9, "Digit9": 10, "Digit0": 11, "Minus": 12, "Equal": 13, "Backspace": 14, "Tab": 15,
		"KeyQ": 16, "KeyW": 17, "KeyE": 18, "KeyR": 19, "KeyT": 20, "KeyY": 21, "KeyU": 22, "KeyI": 23, "KeyO": 24, "KeyP": 25,
		"BracketLeft": 26, "BracketRight": 27, "Enter": 28, "ControlLeft": 29,
		"KeyA": 30, "KeyS": 31, "KeyD": 32, "KeyF": 33, "KeyG": 34, "KeyH": 35, "KeyJ": 36, "KeyK": 37, "KeyL": 38,
		"Semicolon": 39, "Quote": 40, "Backquote": 41, "ShiftLeft": 42, "Backslash": 43,
		"KeyZ": 44, "KeyX": 45, "KeyC": 46, "KeyV": 47, "KeyB": 48, "KeyN": 49, "KeyM": 50,
		"Comma": 51, "Period": 52, "Slash": 53, "ShiftRight": 54, "NumpadMultiply": 55, "AltLeft": 56, "Space": 57, "CapsLock": 58,
		"F1": 59, "F2": 60, "F3": 61, "F4": 62, "F5": 63, "F6": 64, "F7": 65, "F8": 66, "F9": 67, "F10": 68,
		"ScrollLock": 70, "Numpad7": 71, "Numpad8": 72, "Numpad9": 73, "NumpadSubtract": 74,
		"Numpad4": 75, "Numpad5": 76, "Numpad6": 77, "NumpadAdd": 78, "Numpad1": 79, "Numpad2": 80, "Numpad3": 81,
		"Numpad0": 82, "NumpadDecimal": 83, "IntlBackslash": 86, "F11": 87, "F12": 88,
	}
	for k, v := range iguais {
		teclas[k] = tecla{v, uint16(v), false}
	}
	for k, v := range map[string]tecla{
		"NumLock": {69, 0x45, true}, "IntlRo": {89, 0x73, false}, "NumpadComma": {121, 0x7E, false},
		"NumpadEnter": {96, 0x1C, true}, "ControlRight": {97, 0x1D, true}, "NumpadDivide": {98, 0x35, true},
		"PrintScreen": {99, 0x37, true}, "AltRight": {100, 0x38, true},
		"Home": {102, 0x47, true}, "ArrowUp": {103, 0x48, true}, "PageUp": {104, 0x49, true},
		"ArrowLeft": {105, 0x4B, true}, "ArrowRight": {106, 0x4D, true}, "End": {107, 0x4F, true},
		"ArrowDown": {108, 0x50, true}, "PageDown": {109, 0x51, true}, "Insert": {110, 0x52, true}, "Delete": {111, 0x53, true},
		"MetaLeft": {125, 0x5B, true}, "MetaRight": {126, 0x5C, true}, "ContextMenu": {127, 0x5D, true},
	} {
		teclas[k] = v
	}
}
