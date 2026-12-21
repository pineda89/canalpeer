package main

import (
	"encoding/json"
	"sync"

	"canalpeer.com/core/mobile"
)

// zapRow is a channel of the guide pane a channel was chosen from.
type zapRow struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// zapContext is where the playing channel was chosen in the guide: the pane's
// node (opaque to Go, the page's own key) and its rows. The arrows in mpv move
// through it; the guide reopens on it.
type zapContext struct {
	mu    sync.Mutex
	node  string
	rows  []zapRow
	index int
}

func (z *zapContext) set(node string, rows []zapRow, index int) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.node, z.rows, z.index = node, rows, index
}

// step moves delta rows from current (the row at index, else current's first
// row) as mobile.ZapIndex decides; pos is 1-based. !ok when current is not in
// the context or there is nowhere to go.
func (z *zapContext) step(current string, delta int) (row zapRow, pos, total int, ok bool) {
	z.mu.Lock()
	defer z.mu.Unlock()
	i := z.index
	if i < 0 || i >= len(z.rows) || z.rows[i].ID != current {
		i = -1
		for j, r := range z.rows {
			if r.ID == current {
				i = j
				break
			}
		}
		if i < 0 {
			return zapRow{}, 0, 0, false
		}
	}
	ids := make([]string, len(z.rows))
	for j, r := range z.rows {
		ids[j] = r.ID
	}
	b, _ := json.Marshal(ids)
	j := mobile.ZapIndex(string(b), i, delta)
	if j < 0 {
		return zapRow{}, 0, 0, false
	}
	z.index = j
	return z.rows[j], j + 1, len(z.rows), true
}

// nav is {"node", "id"} of the playing row, for the guide to reopen on it; ""
// without a context.
func (z *zapContext) nav() string {
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.index < 0 || z.index >= len(z.rows) {
		return ""
	}
	b, _ := json.Marshal(map[string]string{"node": z.node, "id": z.rows[z.index].ID})
	return string(b)
}

// playing is the context's playing row; zero without one.
func (z *zapContext) playing() zapRow {
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.index < 0 || z.index >= len(z.rows) {
		return zapRow{}
	}
	return z.rows[z.index]
}

// keepFor drops the context unless id is its playing row: a link typed or
// from outside was not chosen in the guide.
func (z *zapContext) keepFor(id string) {
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.index < 0 || z.index >= len(z.rows) || z.rows[z.index].ID != id {
		z.node, z.rows, z.index = "", nil, 0
	}
}
