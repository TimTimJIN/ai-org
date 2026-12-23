package autopilot

import "regexp"

// ReleaseState is a rehearsal model, never an authority to mutate git or
// installed settings. Approval provenance must be checked by the host.
type ReleaseState struct {
	Project, Remote, Installed, Previous, Accepted string
	Generation                                     uint64
	Held                                           bool
}
type Change struct {
	Project, Action, From, To string
	Observed                  ReleaseState
}

var exactCommit = regexp.MustCompile("^[0-9a-f]{40}$")

// Propose binds each decision to one project, action, revision and observed
// destination. A new remote revision or intervening rollback invalidates it.
func (s ReleaseState) Propose(action, target string) (Change, error) {
	if s.Held || !stepID.MatchString(s.Project) || !exactCommit.MatchString(s.Remote) || !exactCommit.MatchString(s.Installed) || !exactCommit.MatchString(target) || s.Generation == ^uint64(0) {
		return Change{}, ErrBlocked
	}
	if (s.Accepted != "" && s.Accepted != s.Installed) || (s.Previous != "" && !exactCommit.MatchString(s.Previous)) {
		return Change{}, invalid
	}
	c := Change{s.Project, action, s.Installed, target, s}
	switch action {
	case "push":
		c.From = s.Remote
	case "switch":
		if s.Remote != target {
			return Change{}, ErrBlocked
		}
	case "rollback":
		if target != s.Previous {
			return Change{}, ErrBlocked
		}
	case "accept":
		if target != s.Installed || target == s.Accepted {
			return Change{}, ErrBlocked
		}
		c.From = s.Accepted
	default:
		return Change{}, invalid
	}
	if c.From == target {
		return Change{}, ErrBlocked
	}
	return c, nil
}

// Rehearse changes only the returned value. No approval is inferred from
// test success, a remote match, or an earlier decision on another action.
func (s ReleaseState) Rehearse(request Change, decision *Change, verified bool) (ReleaseState, error) {
	current, e := s.Propose(request.Action, request.To)
	if e != nil || decision == nil || !verified || current != request || current != *decision {
		return s, ErrBlocked
	}
	switch current.Action {
	case "push":
		s.Remote = current.To
	case "switch", "rollback":
		s.Previous, s.Installed = s.Installed, current.To
		s.Accepted = ""
	case "accept":
		s.Accepted = current.To
	}
	s.Generation++
	return s, nil
}
