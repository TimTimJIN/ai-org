package editing

// RecoveryTarget contains only the information needed for a human to identify
// an interrupted session. Presence does not establish that the owner has stopped.
type RecoveryTarget struct {
	Agent, Since, Claim string
}

// InspectOwner never creates a lock or releases a claim. Recover rechecks the
// exact identifier inside the write lock after the user confirms the decision.
func (m *Manager) InspectOwner() (*RecoveryTarget, error) {
	snapshot, err := m.snapshot()
	if err != nil {
		return nil, err
	}
	o, f := snapshot.current()
	if f != nil {
		return nil, f
	}
	if o == nil {
		return nil, nil
	}
	return &RecoveryTarget{
		Agent: plain(o["agent"].(string)),
		Since: plain(o["since"].(string)),
		Claim: plain(o["claim_id"].(string)),
	}, nil
}
