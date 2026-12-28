package main

import (
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// PowerSettingRegisterNotification supplies the initial values and subsequent
// changes. Separate registration IDs prevent stale callbacks crossing probes.
var powerDLL = syscall.NewLazyDLL("powrprof.dll")
var subscribePower = powerDLL.NewProc("PowerSettingRegisterNotification")
var unsubscribePower = powerDLL.NewProc("PowerSettingUnregisterNotification")
var queryWTS = syscall.NewLazyDLL("wtsapi32.dll").NewProc("WTSQuerySessionInformationW")
var freeWTS = syscall.NewLazyDLL("wtsapi32.dll").NewProc("WTSFreeMemory")
var seq atomic.Uintptr
var listeners sync.Map
var notifyPower = syscall.NewCallback(powerChanged)
var displayIDs = [...]syscall.GUID{
	{Data1: 0x6fe69556, Data2: 0x704a, Data3: 0x47a0, Data4: [8]byte{0x8f, 0x24, 0xc2, 0x8d, 0x93, 0x6f, 0xda, 0x47}},
	{Data1: 0x2b84c20e, Data2: 0xad23, Data3: 0x4ddf, Data4: [8]byte{0x93, 0xdb, 0x05, 0xff, 0xbd, 0x7e, 0xfc, 0xa5}},
}

type powerMessage struct {
	ID          syscall.GUID
	Size, Value uint32
}
type subscription struct{ Callback, ID uintptr }
type readings struct {
	mu             sync.Mutex
	panel, session uint32
}

func powerChanged(id, kind uintptr, msg *powerMessage) uintptr {
	v, ok := listeners.Load(id)
	if !ok || kind != 0x8013 || msg == nil || msg.Size != 4 {
		return 0
	}
	r := v.(*readings)
	r.mu.Lock()
	defer r.mu.Unlock()
	switch msg.ID {
	case displayIDs[0]:
		r.panel = msg.Value
	case displayIDs[1]:
		r.session = msg.Value
	}
	return 0
}

func unlocked() bool {
	var p *[5]uint32
	var n uint32
	if queryWTS.Find() != nil || freeWTS.Find() != nil {
		return false
	}
	ok, _, _ := queryWTS.Call(0, 0xffffffff, 25, uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&n)))
	if ok == 0 || p == nil {
		return false
	}
	defer freeWTS.Call(uintptr(unsafe.Pointer(p)))
	return n >= 20 && p[0] == 1 && p[2] != 0 && p[3] == 0 && p[4] == 1
}

func classify(panel, session uint32, active bool) string {
	if active {
		if panel == 0 && session == 0 {
			return "off"
		}
		if (panel == 1 || panel == 2) && (session == 1 || session == 2) {
			return "on"
		}
	}
	return "unknown"
}

func displayState() string {
	if subscribePower.Find() != nil || unsubscribePower.Find() != nil || !unlocked() {
		return "unknown"
	}
	id := seq.Add(1)
	r := &readings{panel: 3, session: 3}
	listeners.Store(id, r)
	defer listeners.Delete(id)
	sub := subscription{notifyPower, id}
	for i := range displayIDs {
		var handle uintptr
		rc, _, _ := subscribePower.Call(uintptr(unsafe.Pointer(&displayIDs[i])), 2, uintptr(unsafe.Pointer(&sub)), uintptr(unsafe.Pointer(&handle)))
		if rc != 0 || handle == 0 {
			return "unknown"
		}
		defer unsubscribePower.Call(handle)
	}
	time.Sleep(100 * time.Millisecond)
	active := unlocked()
	r.mu.Lock()
	defer r.mu.Unlock()
	return classify(r.panel, r.session, active)
}

type offReview struct {
	ClaudeRevision string
	OpenMajor      *int
}

func (r release) reviewOK(state func() string) bool {
	if !r.Tests || !r.Claude {
		return false
	}
	o := r.OffReview
	if r.Gemini {
		return o == nil
	}
	return o != nil && commitRE.MatchString(r.Revision) && o.ClaudeRevision == r.Revision && o.OpenMajor != nil && *o.OpenMajor == 0 && state() == "off"
}
