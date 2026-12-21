package mobile

import "encoding/json"

// ZapIndex is the row to zap to from row index of ids (a JSON array of
// channel ids): the next one in the direction of delta's sign, wrapping, that
// is not the channel playing. -1 when there is none or the input is bad.
func ZapIndex(idsJSON string, index, delta int) int {
	var ids []string
	if json.Unmarshal([]byte(idsJSON), &ids) != nil || index < 0 || index >= len(ids) || delta == 0 {
		return -1
	}
	step := 1
	if delta < 0 {
		step = len(ids) - 1
	}
	for j := (index + step) % len(ids); j != index; j = (j + step) % len(ids) {
		if ids[j] != ids[index] {
			return j
		}
	}
	return -1
}
