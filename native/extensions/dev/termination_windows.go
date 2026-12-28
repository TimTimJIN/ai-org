package dev

import (
	"errors"
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

// An uncertain stop must retain the workspace. A negative count means the
// system could not supply a count, not that the job was empty.
var ErrStopUnconfirmed = errors.New("process tree stop unconfirmed")

type jobFailure struct {
	cause              error
	requested, checked time.Time
	remaining          int
}

func (e *jobFailure) Unwrap() error { return e.cause }
func (e *jobFailure) Error() string {
	return fmt.Sprintf("%v (stop=%s checked=%s active=%d)", e.cause, e.requested.UTC().Format(time.RFC3339Nano), e.checked.UTC().Format(time.RFC3339Nano), e.remaining)
}
func activeProcesses(job uintptr) (int, error) {
	var info accounting
	ok, _, err := queryJob.Call(job, 1, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), 0)
	if ok == 0 {
		return -1, err
	}
	return int(info.active), nil
}
func terminateTree(job uintptr) error {
	if ok, _, err := killJob.Call(job, 1); ok == 0 {
		return fmt.Errorf("子プロセス停止失敗: %w", err)
	}
	return nil
}

type jobControl struct {
	count func(uintptr) (int, error)
	kill  func(uintptr) error
}

func (c jobControl) wait(job uintptr, until time.Time) (int, error) {
	for {
		n, err := c.count(job)
		if err != nil {
			return -1, err
		}
		if n == 0 {
			return 0, nil
		}
		if n < 0 || !time.Now().Before(until) {
			return n, errors.New("検証の子プロセスが終了しません。")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A successful tool may leave short-lived helpers. Only verified cleanup
// permits this grace path. A failed query is never a normal grace expiry.
func (c jobControl) settle(job uintptr, cause error, end time.Time, grace time.Duration) (error, error) {
	if cause == nil {
		until := end
		if grace > 0 {
			until = time.Now().Add(min(grace, max(0, time.Until(end))))
		}
		n, err := c.wait(job, until)
		if err == nil {
			return nil, nil
		}
		if grace == 0 || n < 0 {
			cause = err
		}
	}
	requested := time.Now()
	stopErr := c.kill(job)
	left, checkErr := c.wait(job, time.Now().Add(5*time.Second))
	failure := &jobFailure{cause, requested, time.Now(), left}
	if stopErr != nil || checkErr != nil {
		failure.cause = errors.Join(ErrStopUnconfirmed, cause, stopErr, checkErr)
		return nil, failure
	}
	if cause != nil {
		return failure, nil
	}
	return nil, nil
}

func abortSuspended(h syscall.Handle, cause error) error {
	end := syscall.TerminateProcess(h, 1)
	result, err := syscall.WaitForSingleObject(h, 5000)
	if err != nil || result != syscall.WAIT_OBJECT_0 {
		return errors.Join(ErrStopUnconfirmed, cause, end, err)
	}
	return cause
}
