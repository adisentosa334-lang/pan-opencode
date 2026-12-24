import os, pty, select, time

IN, OUT = "/tmp/ws-pty.in", "/tmp/ws-pty.out"
USER = "wsuser"
# login with username passed as arg; password + captcha codes fed via pty

def main():
    cmd = ("export XDG_RUNTIME_DIR=/run/user/1001; "
           "windscribe-cli login test145431")
    pid, fd = pty.fork()
    if pid == 0:
        os.environ["XDG_RUNTIME_DIR"] = "/run/user/1001"
        os.execvp("/bin/sh", ["/bin/sh", "-c", cmd])
    infd = os.open(IN, os.O_RDWR)
    while True:
        r, _, _ = select.select([fd, infd], [], [], 1.0)
        if fd in r:
            try:
                data = os.read(fd, 4096)
            except OSError:
                break
            if not data:
                break
            with open(OUT, "ab") as f:
                f.write(data)
        if infd in r:
            c = os.read(infd, 4096)
            if not c:
                continue
            try:
                os.write(fd, c)
            except OSError:
                pass
        try:
            wpid, _ = os.waitpid(pid, os.WNOHANG)
            if wpid == pid:
                with open(OUT, "ab") as f:
                    f.write(b"\n===EXIT===\n")
                break
        except ChildProcessError:
            break

main()
