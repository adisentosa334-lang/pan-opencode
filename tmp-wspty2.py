import os, pty, select, time

IN = "/tmp/ws-pty.fifo"
OUT = "/tmp/ws-pty.out"
CMD = "export XDG_RUNTIME_DIR=/run/user/1001; windscribe-cli login test145431"

def main():
    pid, fd = pty.fork()
    if pid == 0:
        os.environ["XDG_RUNTIME_DIR"] = "/run/user/1001"
        os.execvp("/bin/sh", ["/bin/sh", "-c", CMD])
    # open writer first (non-blocking), then reader -> no FIFO deadlock
    inw = os.open(IN, os.O_WRONLY | os.O_NONBLOCK)
    inr = os.open(IN, os.O_RDONLY)
    with open(OUT, "w"):
        pass
    while True:
        r, _, _ = select.select([fd, inr], [], [], 1.0)
        if fd in r:
            try:
                data = os.read(fd, 4096)
            except OSError:
                break
            if not data:
                break
            with open(OUT, "ab") as f:
                f.write(data)
        if inr in r:
            c = os.read(inr, 4096)
            if c:
                try:
                    os.write(fd, c)
                except OSError:
                    pass
        try:
            wp, _ = os.waitpid(pid, os.WNOHANG)
            if wp == pid:
                with open(OUT, "ab") as f:
                    f.write(b"\n===EXIT===\n")
                break
        except ChildProcessError:
            break
    # leave inw open so external writers never see EOF

main()
