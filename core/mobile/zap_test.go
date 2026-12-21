package mobile

import "testing"

func TestZapIndex(t *testing.T) {
	for _, c := range []struct {
		ids          string
		index, delta int
		want         int
	}{
		{`["A","B","C"]`, 0, -1, 2},
		{`["A","B","C"]`, 2, 1, 0},
		{`["A","B","C"]`, 1, 1, 2},
		{`["A","B","A"]`, 2, 1, 1},
		{`["A","B","A"]`, 0, -1, 1},
		{`["A","A"]`, 0, 1, -1},
		{`[]`, 0, 1, -1},
		{`["A"]`, 5, 1, -1},
		{`["A","B"]`, -1, 1, -1},
		{`"x"`, 0, 1, -1},
	} {
		if got := ZapIndex(c.ids, c.index, c.delta); got != c.want {
			t.Errorf("ZapIndex(%s, %d, %d) = %d, want %d", c.ids, c.index, c.delta, got, c.want)
		}
	}
}
