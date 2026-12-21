package lists_test

import (
	"strings"
	"testing"

	"canalpeer.com/core/lists"
	"canalpeer.com/core/mobile"
)

// Whenever mobile.Normalize accepts a link, the lists recogniser reads the
// same id from it.
func TestChannelIDAgreesWithNormalize(t *testing.T) {
	compared, live := 0, false
	for _, in := range lists.LinkForms() {
		want, err := mobile.Normalize(in)
		if err != nil {
			continue
		}
		compared++
		live = live || strings.Contains(in, "canalpeer.com/live/")
		if got, ok := lists.ChannelID(in); !ok || got != want {
			t.Errorf("%s: ChannelID %q %v, Normalize %q", in, got, ok, want)
		}
	}
	if compared == 0 {
		t.Fatal("Normalize accepted none of the inputs: nothing was compared")
	}
	if !live {
		t.Fatal("the canalpeer.com/live link was not compared")
	}
}
