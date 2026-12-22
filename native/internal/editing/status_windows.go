package editing

// Status deliberately excludes proof and claim ID from command output.
type Status struct {
	Case      string  `json:"case"`
	State     string  `json:"state"`
	Phase     string  `json:"phase"`
	RequestID *string `json:"request_id"`
	Direction string  `json:"direction"`
	Needs     bool    `json:"needs_direction_confirmation"`
	Owner     *string `json:"owner"`
	Since     *string `json:"owner_since"`
	Mine      bool    `json:"mine"`
	TokenFile *string `json:"token_file"`
	Turn      string  `json:"-"`
}

func (m *Manager) Status(token string) (Status, error) {
	s := Status{Case: m.caseID()}
	err := m.store.WithLock(func() error { return m.fillStatus(&s, token) })
	return s, err
}

// Observe is a read-only report, never an authorization decision. It does
// not create a gate or .editing directory for an untouched case.
func (m *Manager) Observe() (Status, error) {
	s := Status{Case: m.caseID()}
	e := m.fillStatus(&s, "")
	return s, e
}

func (m *Manager) fillStatus(s *Status, token string) error {
	c, e := m.snapshot()
	if e != nil {
		return e
	}
	v, f := c.controlView()
	if f != nil {
		return f
	}
	owner, f := c.current()
	if f != nil {
		return f
	}
	s.State, _ = str(v, "state")
	s.Phase, _ = str(v, "phase")
	if id, ok := str(v, "request_id"); ok {
		s.RequestID = &id
	}
	direction, _ := str(v, "direction")
	s.Direction = plain(direction)
	s.Needs = v["needs_direction_confirmation"] == true
	if owner != nil {
		agent := plain(owner["agent"].(string))
		since := plain(owner["since"].(string))
		s.Owner = &agent
		s.Since = &since
		_, fail := c.requireOwner(token)
		s.Mine = fail == nil
	}
	r := m.readRoles()
	s.Turn = r.warning
	if s.Turn == "" {
		pair := rolePlans[r.plan]
		s.Turn = "担当予定：実装 " + pair[0] + " → レビュー " + pair[1]
		if r.alternate {
			s.Turn += "（交互）"
		}
		if s.Owner != nil && agentSide(*s.Owner) == pair[1] {
			s.Turn += "。レビュー担当です。実装前に利用者に確認してください。"
		}
	}
	return nil
}
