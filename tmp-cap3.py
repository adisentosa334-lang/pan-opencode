#!/usr/bin/env python3
import sys
path = sys.argv[1] if len(sys.argv) > 1 else "/tmp/ws-pty.out"
raw = open(path, "rb").read().decode("utf-8", "replace")
lines = raw.replace("\r\n", "\n").split("\n")
idx = None
for i, l in enumerate(lines):
    if "type the numbers" in l:
        idx = i
if idx is None:
    print("NO_CAPTCHA; last:", lines[-3:]); sys.exit(2)
art = [lines[idx-5+k] for k in range(5)]
W = max(len(r) for r in art)
art = [r.ljust(W) for r in art]
def lit(r, c):
    return 0 <= c < W and art[r][c] not in " \t"
col_active = [any(lit(r, c) for r in range(5)) for c in range(W)]
runs = []
c = 0
while c < W:
    if col_active[c]:
        s = c
        while c < W and col_active[c]:
            c += 1
        runs.append((s, c - 1))
    else:
        c += 1
print("ACTIVE RUNS:", runs)
blocks = runs[:4]
if len(blocks) < 4:
    print("need 4 blocks, got", len(blocks)); sys.exit(3)
SEG = {
 "0": frozenset({"T","UL","UR","LL","LR","B"}),
 "1": frozenset({"UR","LR"}),
 "2": frozenset({"T","UL","M","LR","B"}),
 "3": frozenset({"T","UL","M","UR","LR","B"}),
 "4": frozenset({"UL","UR","M","LR"}),
 "5": frozenset({"T","UL","M","LR","B"}),
 "6": frozenset({"T","UL","M","LL","LR","B"}),
 "7": frozenset({"T","UR","LR"}),
 "8": frozenset({"T","UL","UR","M","LL","LR","B"}),
 "9": frozenset({"T","UL","UR","M","LR","B"}),
}
INV = {}
for d, v in SEG.items():
    INV[v] = d
digs = []
for (s, e) in blocks:
    L, R = s, e
    segs = set()
    if any(lit(0, x) for x in range(L, R+1)): segs.add("T")
    if any(lit(2, x) for x in range(L, R+1)): segs.add("M")
    if any(lit(4, x) for x in range(L, R+1)): segs.add("B")
    if lit(1, L): segs.add("UL")
    if lit(1, R): segs.add("UR")
    if lit(3, L): segs.add("LL")
    if lit(3, R): segs.add("LR")
    d = INV.get(frozenset(segs), "?")
    digs.append(d)
print("PICK=" + "".join(digs))
print("ART:", art)
