package editing

// WithIdle checks the owner and pause generation under the case gate. The
// callback must not reacquire the gate. A worker must recheck before dispatch.
func (m *Manager) WithIdle(fn func(controlID string) error) error {
	return m.store.WithLock(func() error {
		c, e := m.snapshot()
		if e != nil {
			return e
		}
		v, err := c.controlView()
		if err != nil {
			return err
		}
		owner, err := c.current()
		if err != nil {
			return err
		}
		if v["state"] != "active" || owner != nil {
			return valueErr("案件は停止中または作業中です。")
		}
		id, _ := str(v, "request_id")
		return fn(id)
	})
}
