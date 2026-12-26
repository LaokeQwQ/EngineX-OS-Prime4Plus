package qmlpage

// common gives for each entry of a its counterpart in b (or -1): a longest common subsequence, found from both ends inwards.
func common(a, b []uint64) []int {
	out := make([]int, len(a))
	for i := range out {
		out[i] = -1
	}
	from, endA, endB := 0, len(a), len(b)
	for from < endA && from < endB && a[from] == b[from] {
		out[from] = from
		from++
	}
	for endA > from && endB > from && a[endA-1] == b[endB-1] {
		endA--
		endB--
		out[endA] = endB
	}
	a, b = a[from:endA], b[from:endB]
	if len(a) == 0 || len(b) == 0 || len(a)*len(b) > 4<<20 {
		return out
	}
	w := len(b) + 1
	longest := make([]int32, (len(a)+1)*w)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				longest[i*w+j] = longest[(i+1)*w+j+1] + 1
			} else {
				longest[i*w+j] = max(longest[(i+1)*w+j], longest[i*w+j+1])
			}
		}
	}
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch {
		case a[i] == b[j]:
			out[from+i] = from + j
			i++
			j++
		case longest[(i+1)*w+j] >= longest[i*w+j+1]:
			i++
		default:
			j++
		}
	}
	return out
}

// span is a piece of the three versions that is not the same in all of them.
type span struct{ b0, b1, m0, m1, n0, n1 int }

func spans(b, m, n []uint64) []span {
	bm, bn := common(b, m), common(b, n)
	var out []span
	last := span{}
	for i := 0; i <= len(b); i++ {
		j, k := len(m), len(n)
		if i < len(b) {
			if j, k = bm[i], bn[i]; j < 0 || k < 0 {
				continue
			}
		}
		if s := (span{last.b1, i, last.m1, j, last.n1, k}); s.b1 > s.b0 || s.m1 > s.m0 || s.n1 > s.n0 {
			out = append(out, s)
		}
		last = span{b1: i + 1, m1: j + 1, n1: k + 1}
	}
	return out
}
