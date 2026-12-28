package mcp

import (
	"sync"
	"syscall"
	"testing"
)

func TestSQLiteProceduresShared(t *testing.T) {
	const workers = 16
	var tables [workers]map[string]*syscall.Proc
	start := make(chan struct{})
	var group sync.WaitGroup
	for i := range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			table, err := sqliteProcedures()
			if err != nil {
				t.Error(err)
				return
			}
			tables[i] = table
		}()
	}
	close(start)
	group.Wait()
	for i, table := range tables {
		for _, name := range []string{"open_v2", "close", "prepare_v2", "finalize", "bind_text", "step", "column_text", "column_bytes", "busy_timeout"} {
			if table[name] == nil || table[name] != tables[0][name] {
				t.Fatalf("worker %d: missing or unshared %s", i, name)
			}
		}
	}
}
