package funcsize

import (
	"cmp"
	"maps"
	"slices"
)

type fileKey struct {
	Key  Key
	File string
}

// sameKey notes a rise that ranking hides: functions sharing a key can trade
// sizes between files. Within one file ranking alone cannot establish identity.
func (r *Report) sameKey(now, base []Func, nowRanks, baseRanks ranks) {
	// Each recorded increase accounts for one identical rise in one file.
	recorded := map[Increase]int{}
	for _, x := range r.Increases {
		if x.Metric == "Function" {
			recorded[Increase{Key: x.Key, Before: x.Before, After: x.After}]++
		}
	}
	old, files := byFile(base), byFile(now)
	// A fixed order decides which of two identical rises is noted.
	order := slices.SortedFunc(maps.Keys(files), func(a, b fileKey) int {
		return cmp.Or(compareKey(a.Key, b.Key), cmp.Compare(a.File, b.File))
	})
	for _, fk := range order {
		values := files[fk]
		if len(nowRanks[fk.Key]) < 2 && len(baseRanks[fk.Key]) < 2 {
			continue
		}
		// Even unchanged ranks can conceal a change of identity.
		if fk.File != "" && (len(values) > 1 || len(old[fk]) > 1) && values[0] > ListLimit {
			r.Notes = append(r.Notes, Finding{"same-file-ambiguous", fk.Key, 0, len(old[fk]), len(values), fk.File})
		}
		for i, v := range values {
			prev := 0
			if i < len(old[fk]) {
				prev = old[fk][i]
			}
			if v <= ListLimit || v <= prev {
				continue
			}
			if id := (Increase{Key: fk.Key, Before: prev, After: v}); recorded[id] > 0 {
				recorded[id]--
			} else {
				r.Notes = append(r.Notes, Finding{"same-key-rise", fk.Key, i, prev, v, fk.File})
			}
		}
	}
}

func byFile(list []Func) map[fileKey][]int {
	out := map[fileKey][]int{}
	for _, f := range list {
		k := fileKey{f.Key, f.File}
		out[k] = append(out[k], f.Value)
	}
	for _, v := range out {
		slices.Sort(v)
		slices.Reverse(v)
	}
	return out
}
