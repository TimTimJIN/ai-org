"""Isolate a Python test process and its descendants on Windows."""
import os
from pathlib import Path
import runpy
import sys


def join_job():
    import ctypes as c
    from ctypes import wintypes as w

    class Limits(c.Structure):
        _fields_ = [("process_time", c.c_int64), ("job_time", c.c_int64),
                    ("flags", w.DWORD), ("minimum", c.c_size_t), ("maximum", c.c_size_t),
                    ("count", w.DWORD), ("affinity", c.c_size_t),
                    ("priority", w.DWORD), ("scheduling", w.DWORD)]

    class ExtendedLimits(c.Structure):
        _fields_ = [("basic", Limits), ("io", c.c_uint64 * 6), ("memory", c.c_size_t * 4)]

    api = c.WinDLL("kernel32", use_last_error=True)
    api.CreateJobObjectW.argtypes = [c.c_void_p, w.LPCWSTR]
    api.CreateJobObjectW.restype = w.HANDLE
    api.SetInformationJobObject.argtypes = [w.HANDLE, c.c_int, c.c_void_p, w.DWORD]
    api.GetCurrentProcess.restype = w.HANDLE
    api.AssignProcessToJobObject.argtypes = [w.HANDLE, w.HANDLE]
    job = api.CreateJobObjectW(None, None)
    if not job:
        raise c.WinError(c.get_last_error())
    limits = ExtendedLimits()
    limits.basic.flags = 0x2000  # JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
    if not api.SetInformationJobObject(job, 9, c.byref(limits), c.sizeof(limits)):
        raise c.WinError(c.get_last_error())
    if not api.AssignProcessToJobObject(job, api.GetCurrentProcess()):
        raise c.WinError(c.get_last_error())
    # Only this process owns the non-inheritable handle. The OS closes it at exit.


if __name__ == "__main__":
    if os.name == "nt":
        join_job()
    sys.path[0] = str(Path.cwd())
    if sys.argv[1:3] == ["-m", "unittest"]:
        sys.argv = sys.argv[2:]
        runpy.run_module("unittest", run_name="__main__", alter_sys=True)
    else:
        raise SystemExit("expected unittest")
