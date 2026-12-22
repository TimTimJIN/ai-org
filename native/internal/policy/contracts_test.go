package policy

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
)

type contract struct {
	ID, Rule    string
	Allow, Deny [][]any
}

func verify(rows []contract) error {
	tests := map[string]any{"CLAIM": CanAcquire, "WRITE": CanWrite, "RECOVER": CanRecover, "TURN": CanRotate, "AUTO": CanRun}
	for _, r := range rows {
		fn, ok := tests[r.ID]
		if !ok || r.Rule == "" || len(r.Allow) == 0 || len(r.Deny) == 0 {
			return fmt.Errorf("invalid or duplicate %s", r.ID)
		}
		delete(tests, r.ID)
		for want, examples := range map[bool][][]any{true: r.Allow, false: r.Deny} {
			for _, args := range examples {
				v := reflect.ValueOf(fn)
				if len(args) != v.Type().NumIn() {
					return fmt.Errorf("%s arity", r.ID)
				}
				var inputs []reflect.Value
				for i, a := range args {
					if reflect.TypeOf(a) != v.Type().In(i) {
						return fmt.Errorf("%s argument %d", r.ID, i)
					}
					inputs = append(inputs, reflect.ValueOf(a))
				}
				if v.Call(inputs)[0].Bool() != want {
					return fmt.Errorf("%s %v want %t", r.ID, args, want)
				}
			}
		}
	}
	if len(tests) > 0 {
		return fmt.Errorf("missing %d contracts", len(tests))
	}
	return nil
}
func TestContracts(t *testing.T) {
	data, err := os.ReadFile("contracts.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []contract
	if err = json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	if err = verify(rows); err != nil {
		t.Fatal(err)
	}
	for i := range rows {
		bad := append([]contract(nil), rows...)
		bad[i].Deny = nil
		if verify(bad) == nil || verify(rows[:i]) == nil {
			t.Fatal("missing example or rule accepted")
		}
	}
}
