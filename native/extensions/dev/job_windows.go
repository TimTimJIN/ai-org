package dev

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	kernel       = syscall.NewLazyDLL("kernel32.dll")
	createJob    = kernel.NewProc("CreateJobObjectW")
	setJob       = kernel.NewProc("SetInformationJobObject")
	assignJob    = kernel.NewProc("AssignProcessToJobObject")
	queryJob     = kernel.NewProc("QueryInformationJobObject")
	killJob      = kernel.NewProc("TerminateJobObject")
	resumeThread = kernel.NewProc("ResumeThread")
)

type basicLimits struct {
	processTime, jobTime int64
	flags                uint32
	minimum, maximum     uintptr
	count                uint32
	affinity             uintptr
	priority, scheduling uint32
}
type extendedLimits struct {
	basic  basicLimits
	io     [6]uint64
	memory [4]uintptr
}
type accounting struct {
	times                             [4]int64
	faults, total, active, terminated uint32
}

func waitEmpty(job uintptr, until time.Time) error {
	for {
		var info accounting
		ok, _, e := queryJob.Call(job, 1, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), 0)
		if ok == 0 {
			return e
		}
		if info.active == 0 {
			return nil
		}
		if time.Now().After(until) {
			return errors.New("検証の子プロセスが終了しません。")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Do not propagate parent session tokens, API keys or Git overrides.
// This is a trusted checkout, not a sandbox for untrusted source code.
func checkEnvironment() []uint16 {
	names := []string{"APPDATA", "COMSPEC", "GOARCH", "GOCACHE", "GOMODCACHE", "GOOS", "GOPATH", "GOPROXY", "GOROOT", "GOTOOLCHAIN", "HOMEDRIVE", "HOMEPATH", "JAVA_HOME", "LOCALAPPDATA", "NUMBER_OF_PROCESSORS", "OS", "PATH", "PATHEXT", "PROCESSOR_ARCHITECTURE", "PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "SYSTEMDRIVE", "SYSTEMROOT", "TEMP", "TMP", "USERDOMAIN", "USERNAME", "USERPROFILE", "WINDIR"}
	sort.Strings(names)
	var env []uint16
	for _, name := range names {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, utf16.Encode([]rune(name+"="+v))...)
			env = append(env, 0)
		}
	}
	return append(env, 0, 0)
}

func ordinaryUser() error {
	t, e := syscall.OpenCurrentProcessToken()
	if e != nil {
		return e
	}
	defer t.Close()
	var elevated, size uint32
	if e = syscall.GetTokenInformation(t, syscall.TokenElevation, (*byte)(unsafe.Pointer(&elevated)), 4, &size); e != nil {
		return e
	}
	if elevated != 0 || size != 4 {
		return errors.New("検証は通常権限で実行してください。")
	}
	return nil
}

// runCheck starts suspended so no descendant can escape before assignment.
// Success requires both the root exit code and an empty job. A timeout or
// unexpected surviving child retains the claim even if termination succeeds.
func runCheck(dir string, argv []string, out io.Writer, timeout time.Duration) error {
	return runJob(context.Background(), dir, argv, out, timeout, checkEnvironment(), nil)
}

// RunProbe runs a fixed diagnostic command under the same Windows process-tree
// boundary as project validation, keeping diagnostics separate from JSON output.
func RunProbe(ctx context.Context, dir string, argv, environment []string, out io.Writer, timeout time.Duration) error {
	if len(argv) == 0 || !filepath.IsAbs(argv[0]) || len(environment) == 0 {
		return errors.New("invalid diagnostic")
	}
	return runJob(ctx, dir, argv, out, timeout, environmentBlock(environment), &quiet{})
}

// RunTool runs a program with input and separate error output, without a window
// and in the same process tree boundary. What the program left running when it
// exited gets a moment to finish and is then ended, without failing the call.
func RunTool(ctx context.Context, dir string, argv, environment []string, input string, out, problems io.Writer, timeout time.Duration) error {
	if len(argv) == 0 || !filepath.IsAbs(argv[0]) || len(environment) == 0 || problems == nil {
		return errors.New("invalid tool")
	}
	return runJob(ctx, dir, argv, out, timeout, environmentBlock(environment), &quiet{input: input, problems: problems, grace: 5 * time.Second})
}

// quiet is how a program runs without a console window.
type quiet struct {
	input    string
	problems io.Writer     // Nil discards error output.
	grace    time.Duration // Zero treats a surviving child as a failure.
}

func environmentBlock(environment []string) []uint16 {
	sorted := append([]string{}, environment...)
	sort.Slice(sorted, func(i, j int) bool { return strings.ToUpper(sorted[i]) < strings.ToUpper(sorted[j]) })
	var env []uint16
	for _, v := range sorted {
		env = append(env, utf16.Encode([]rune(v))...)
		env = append(env, 0)
	}
	return append(env, 0)
}

// privatePipe is a pipe no child inherits by itself. The ends of os.Pipe are
// inheritable, and a program that holds the other end of its own input never
// sees the input end.
func privatePipe() (r, w *os.File, err error) {
	syscall.ForkLock.Lock()
	defer syscall.ForkLock.Unlock()
	r, w, err = os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	for _, f := range []*os.File{r, w} {
		if err = syscall.SetHandleInformation(syscall.Handle(f.Fd()), syscall.HANDLE_FLAG_INHERIT, 0); err != nil {
			r.Close()
			w.Close()
			return nil, nil, err
		}
	}
	return r, w, nil
}

// ExitError is the code of a command that ran to its own end.
type ExitError uint32

func (e ExitError) Error() string { return fmt.Sprintf("検証の終了コード %d", uint32(e)) }

func runJob(ctx context.Context, dir string, argv []string, out io.Writer, timeout time.Duration, env []uint16, probe *quiet) error {
	if e := ordinaryUser(); e != nil {
		return e
	}
	program := argv[0]
	if strings.ContainsAny(program, "/\\") && !filepath.IsAbs(program) {
		program = filepath.Join(dir, program)
	}
	path, e := exec.LookPath(program)
	if e != nil {
		return e
	}
	args := append([]string{path}, argv[1:]...)
	if strings.EqualFold(filepath.Base(path), "npm.cmd") {
		dir := filepath.Dir(path)
		path = filepath.Join(dir, "node.exe")
		args = append([]string{path, filepath.Join(dir, "node_modules", "npm", "bin", "npm-cli.js")}, argv[1:]...)
	}
	for i := range args {
		args[i] = syscall.EscapeArg(args[i])
	}
	app, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	line, e := syscall.UTF16PtrFromString(strings.Join(args, " "))
	if e != nil {
		return e
	}
	cwd, e := syscall.UTF16PtrFromString(dir)
	if e != nil {
		return e
	}
	job, _, err := createJob.Call(0, 0)
	if job == 0 {
		return err
	}
	defer syscall.CloseHandle(syscall.Handle(job))
	var limits extendedLimits
	limits.basic.flags = 0x2000 // KILL_ON_JOB_CLOSE
	if ok, _, err := setJob.Call(job, 9, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits)); ok == 0 {
		return err
	}

	reader, writer, e := privatePipe()
	if e != nil {
		return e
	}
	defer reader.Close()
	defer writer.Close()
	current, e := syscall.GetCurrentProcess()
	if e != nil {
		return e
	}
	var dup syscall.Handle
	var childIn, childErr, feed, problems *os.File
	if probe != nil {
		// Ends the child inherits. A pipe is used only where something flows.
		childIn, e = os.Open(os.DevNull)
		if e == nil && probe.input != "" {
			childIn.Close()
			childIn, feed, e = privatePipe()
		}
		if e != nil {
			return e
		}
		defer childIn.Close()
		if feed != nil {
			defer feed.Close()
		}
		if probe.problems != nil {
			problems, childErr, e = privatePipe()
		} else {
			childErr, e = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		}
		if e != nil {
			return e
		}
		defer childErr.Close()
		if problems != nil {
			defer problems.Close()
		}
	}
	var pi syscall.ProcessInformation
	var si syscall.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = syscall.STARTF_USESTDHANDLES
	syscall.ForkLock.Lock()
	e = syscall.DuplicateHandle(current, syscall.Handle(writer.Fd()), current, &dup, 0, true, syscall.DUPLICATE_SAME_ACCESS)
	if e == nil {
		si.StdOutput = dup
		si.StdErr = dup
		flags := uint32(4 | syscall.CREATE_UNICODE_ENVIRONMENT)
		if probe != nil {
			flags |= 0x08000000 // CREATE_NO_WINDOW
			si.StdErr = 0
			e = syscall.DuplicateHandle(current, syscall.Handle(childErr.Fd()), current, &si.StdErr, 0, true, syscall.DUPLICATE_SAME_ACCESS)
			if e == nil {
				e = syscall.DuplicateHandle(current, syscall.Handle(childIn.Fd()), current, &si.StdInput, 0, true, syscall.DUPLICATE_SAME_ACCESS)
			}
		}
		if e == nil {
			e = syscall.CreateProcess(app, line, nil, nil, true, flags, &env[0], cwd, &si, &pi)
		}
		if probe != nil {
			for _, h := range []syscall.Handle{si.StdErr, si.StdInput} {
				if h != 0 {
					syscall.CloseHandle(h)
				}
			}
		}
		syscall.CloseHandle(dup)
	}
	syscall.ForkLock.Unlock()
	if e != nil {
		return e
	}
	defer syscall.CloseHandle(pi.Thread)
	defer syscall.CloseHandle(pi.Process)
	writer.Close()
	if probe != nil {
		childIn.Close()
		childErr.Close()
	}
	if ok, _, err := assignJob.Call(job, uintptr(pi.Process)); ok == 0 {
		syscall.TerminateProcess(pi.Process, 1)
		syscall.WaitForSingleObject(pi.Process, 5000)
		return err
	}
	if n, _, err := resumeThread.Call(uintptr(pi.Thread)); uint32(n) == 0xffffffff {
		return err
	}
	copied := make(chan error, 2)
	go func() { _, err := io.Copy(out, reader); copied <- err }()
	if problems != nil {
		go func() { _, err := io.Copy(probe.problems, problems); copied <- err }()
	} else {
		copied <- nil
	}
	if feed != nil {
		go func() {
			io.WriteString(feed, probe.input) // Fails if the program does not read it.
			feed.Close()
		}()
	}
	end := time.Now().Add(timeout)
	var result uint32
	for {
		if e = ctx.Err(); e != nil {
			break
		}
		left := time.Until(end)
		result, e = syscall.WaitForSingleObject(pi.Process, uint32(max(0, min(left.Milliseconds(), 200))))
		if e != nil || result != syscall.WAIT_TIMEOUT || left <= 0 {
			break
		}
	}
	if e == nil && result != syscall.WAIT_OBJECT_0 {
		e = errors.New("検証時間を超過しました。")
	}
	leftover := false
	if e == nil && probe != nil && probe.grace > 0 {
		leftover = waitEmpty(job, time.Now().Add(min(probe.grace, max(0, time.Until(end))))) != nil
	} else if e == nil {
		e = waitEmpty(job, end)
	}
	if e != nil || leftover {
		if ok, _, err := killJob.Call(job, 1); ok == 0 {
			return fmt.Errorf("%w、子プロセス停止失敗 %v", errors.Join(e, errors.New("検証の子プロセスが終了しません。")), err)
		}
		if err := waitEmpty(job, time.Now().Add(5*time.Second)); err != nil {
			return err
		}
	}
	if err := errors.Join(<-copied, <-copied); err != nil {
		return err
	}
	if e != nil {
		return e
	}
	var code uint32
	if e = syscall.GetExitCodeProcess(pi.Process, &code); e != nil {
		return e
	}
	if code != 0 {
		return ExitError(code)
	}
	return nil
}
