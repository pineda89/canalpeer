package lists_test

import (
	"testing"

	"canalpeer.com/core/lists"
	"canalpeer.com/core/mobile"
)

// Whenever mobile.Normalize accepts a link, the lists recogniser reads the
// same id from it. Normalize does not take canalpeer.com/live links yet;
// TestParseLinkForms pins those.
func TestChannelIDAgreesWithNormalize(t *testing.T) {
	compared := 0
	for _, in := range lists.LinkForms() {
		want, err := mobile.Normalize(in)
		if err != nil {
			continue
		}
		compared++
		if got, ok := lists.ChannelID(in); !ok || got != want {
			t.Errorf("%s: ChannelID %q %v, Normalize %q", in, got, ok, want)
		}
	}
	if compared == 0 {
		t.Fatal("Normalize accepted none of the inputs: nothing was compared")
	}
}
