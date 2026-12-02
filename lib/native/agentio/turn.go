package agentio

// TurnGate is the turn bookkeeping of an adapter whose agent runs one turn
// at a time: whether a turn runs, the number of the latest one, so a late
// response or timer knows whether its turn still runs, and whether it was
// interrupted. It has no lock of its own: the adapter keeps it under the
// lock of the state it changes with it.
type TurnGate struct {
	active      bool
	seq         int
	interrupted bool
}

// Begin begins a turn and returns its number. The caller checked that
// none runs.
func (g *TurnGate) Begin() int {
	g.active = true
	g.seq++
	return g.seq
}

// Active reports whether a turn runs.
func (g *TurnGate) Active() bool {
	return g.active
}

// Seq returns the number of the latest turn begun, 0 before the first.
func (g *TurnGate) Seq() int {
	return g.seq
}

// Current reports whether turn is the one running.
func (g *TurnGate) Current(turn int) bool {
	return g.active && g.seq == turn
}

// Interrupted reports whether the turn was marked interrupted.
func (g *TurnGate) Interrupted() bool {
	return g.interrupted
}

// Interrupt marks the running turn interrupted. It returns the turn,
// whether this was the first mark (see Unmark), and false without a
// running turn.
func (g *TurnGate) Interrupt() (turn int, first, ok bool) {
	if !g.active {
		return 0, false, false
	}
	first = !g.interrupted
	g.interrupted = true
	return g.seq, first, true
}

// MarkInterrupted marks the turn interrupted whether or not it runs yet:
// for a close, which stops a run the turn of may begin late.
func (g *TurnGate) MarkInterrupted() {
	g.interrupted = true
}

// Unmark takes back the mark of an Interrupt of turn whose interrupt
// didn't reach the agent, if it was the first and the turn is still the
// latest.
func (g *TurnGate) Unmark(turn int, first bool) {
	if first && g.seq == turn {
		g.interrupted = false
	}
}

// Abandon ends turn, if it runs, as one the agent never got, and reports
// whether it did.
func (g *TurnGate) Abandon(turn int) bool {
	if !g.Current(turn) {
		return false
	}
	g.active, g.interrupted = false, false
	return true
}

// End ends the running turn and clears its mark. It returns the turn,
// whether it was interrupted, and false without a running turn.
func (g *TurnGate) End() (turn int, interrupted, ok bool) {
	if !g.active {
		return 0, false, false
	}
	interrupted = g.interrupted
	g.active, g.interrupted = false, false
	return g.seq, interrupted, true
}
