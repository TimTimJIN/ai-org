package autopilot

// Continued links are explicit ledger declarations. Unlinked intervals include
// final validation and any delay before the next scheduler invitation.
type GapStats struct {
	Count, Within30s    int
	Seconds, MaxSeconds float64
	ExcessSeconds       float64 // Sum of time above 30 seconds per interval.
}

func (g *GapStats) add(v float64) {
	g.Count++
	g.Seconds += v
	g.MaxSeconds = max(g.MaxSeconds, v)
	if v <= 30 {
		g.Within30s++
	} else {
		g.ExcessSeconds += v - 30
	}
}
