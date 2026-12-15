package desktop

import (
	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// disablePressAndHold makes held keys repeat, as a terminal's should,
// rather than open macOS's accent picker. It registers an application
// default, which leaves the user's global setting alone; AppKit still
// interprets keys for input methods.
func disablePressAndHold() {
	if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
		return
	}
	str := func(s string) objc.ID {
		return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), s)
	}
	no := objc.ID(objc.GetClass("NSNumber")).Send(objc.RegisterName("numberWithBool:"), false)
	dict := objc.ID(objc.GetClass("NSDictionary")).Send(objc.RegisterName("dictionaryWithObject:forKey:"), no, str("ApplePressAndHoldEnabled"))
	defaults := objc.ID(objc.GetClass("NSUserDefaults")).Send(objc.RegisterName("standardUserDefaults"))
	defaults.Send(objc.RegisterName("registerDefaults:"), dict)
}
