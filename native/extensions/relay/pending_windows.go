package relay

import "ai-org/native/internal/receipt"

func (t *pendingTicket) owns() bool {
	f := receipt.Pin(t.dir, pending, t.original, []byte(t.want))
	return f != nil && f.Close() == nil
}
func (t *pendingTicket) release() bool {
	return receipt.Release(t.dir, pending, t.original, []byte(t.want))
}
