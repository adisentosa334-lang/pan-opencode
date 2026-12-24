#!/usr/bin/env python3
# Non-pty Windscribe login driver.
# Phase 1: start `windscribe-cli login user pass` with stdin held open on a
#          FIFO; the CAPTCHA art (or success) lands in a plain file - no pty.
# Phase 2: feed the decoded CAPTCHA digits back through the FIFO.
import os, subprocess, sys, time

FIFO = "/tmp/wslogin.fifo"
OUT = "/tmp/wslogin.out"
USER = "test145431"
PW = open("/home/wsuser/.ws-creds").readlines()[1].strip()

mode = sys.argv[1] if len(sys.argv) > 1 else "start"
code = sys.argv[2] if len(sys.argv) > 2 else None

env = {
    "XDG_RUNTIME_DIR": "/run/user/1001",
    "HOME": "/home/wsuser",
    "PATH": "/usr/bin:/bin",
}

if mode == "start":
    try:
        os.remove(FIFO)
    except FileNotFoundError:
        pass
    os.mkfifo(FIFO, 0o600)
    hold = os.open(FIFO, os.O_RDWR)  # keep open so the child's stdin never EOFs
    f = open(OUT, "wb")
    p = subprocess.Popen(
        ["windscribe-cli", "login", USER, PW],
        stdin=hold, stdout=f, stderr=subprocess.STDOUT, env=env,
        start_new_session=True,
    )
    print(f"STARTED pid={p.pid}")

elif mode == "feed":
    assert code, "code required"
    fd = os.open(FIFO, os.O_RDWR)
    os.write(fd, (code + "\n").encode())
    os.close(fd)
    print("FEED", code)

elif mode == "wait":
    deadline = time.time() + 90
    while time.time() < deadline:
        time.sleep(3)
        if os.path.exists("/proc/" + open("/tmp/wslogin.pid").read().strip()) is False:
            break
        try:
            open("/proc/" + open("/tmp/wslogin.pid").read().strip())
        except OSError:
            break
    print("WAIT_DONE")

if mode == "start":
    with open("/tmp/wslogin.pid", "w") as f:
        f.write(str(p.pid))
