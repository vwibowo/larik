//go:build !darwin

package desktop

// disablePressAndHold is for macOS's accent picker; other systems repeat
// held keys.
func disablePressAndHold() {}
