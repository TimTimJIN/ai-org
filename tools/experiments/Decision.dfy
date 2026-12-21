function Decide(active: bool, busy: bool, same: bool): int
  ensures (Decide(active,busy,same) == 1) <==> (active && !busy)
  ensures (Decide(active,busy,same) == 2) <==> (active && busy && same)
  ensures (Decide(active,busy,same) == 0) <==> (!active || (busy && !same))
{
  if !active then 0 else if !busy then 1 else if same then 2 else 0
}

function Rotate(done: bool, alternate: bool, implementer: bool): bool
  ensures !done ==> !Rotate(done,alternate,implementer)
  ensures Rotate(done,alternate,implementer) <==> (done && alternate && implementer)
{
  if done then alternate && implementer else false
}
