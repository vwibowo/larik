package desktop

import (
	"os"
	"testing"
)

// The tests change Desktop's state directly, where the app's handlers and
// watchers bump the revision: their windows bump it in every frame.
func TestMain(m *testing.M) {
	frameBumps = true
	os.Exit(m.Run())
}
