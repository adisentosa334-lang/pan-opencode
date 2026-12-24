#!/usr/bin/env python3
import re, sys

path = "/tmp/ws-pty.out"
try:
    raw = open(path, "rb").read().decode("utf-8", "replace")
except Exception as e:
    print("read_fail", e); sys.exit(1)

# find the last CAPTCHA art block: 5 lines between "Logging in"/"type the numbers"
lines = [l for l in raw.split("\n")]
# locate the prompt line index
idx = None
for i, l in enumerate(lines):
    if "type the numbers" in l:
        idx = i
if idx is None:
    print("no_captcha_yet"); sys.exit(2)

# art is 5 rows above the prompt
art = []
j = idx - 1
while len(art) < 5 and j >= 0:
    if any(c in art_row for art_row in [] ) or True:
        art.append(lines[j].rstrip("\r"))
    j -= 1
art = art[:5]
art.reverse()
# art now top->bottom (5 rows)
rows = art
# Build fixed 18-col grid
H = 5
def cell(k, row, col):
    base = 5*k
    p = base + col
    if p < len(rows[row]):
        return rows[row][p]
    return " "

# segment mapping
SEGDIG = {
 "0": (1,0,1,1,1,1,1),
 "1": (0,0,0,0,1,0,1),
 "2": (1,1,1,1,0,1,0),
 "3": (1,1,1,0,1,0,1),
 "4": (0,1,0,1,1,0,1),
 "5": (1,1,1,1,0,0,1),
 "6": (1,1,1,1,0,1,1),
 "7": (1,0,0,0,1,0,1),
 "8": (1,1,1,1,1,1,1),
 "9": (1,1,1,1,1,0,1),
}
# order: T,M,B,UL,UR,LL,LR
def segs(k):
    T = 1 if cell(k,0,1)=="=" else 0
    M = 1 if cell(k,2,1)=="=" else 0
    B = 1 if cell(k,4,1)=="=" else 0
    UL= 1 if cell(k,1,0)=="O" else 0
    UR= 1 if cell(k,1,2)=="O" else 0
    LL= 1 if cell(k,3,0)=="O" else 0
    LR= 1 if cell(k,3,2)=="O" else 0
    return (T,M,B,UL,UR,LL,LR)

inv = {v:k for k,v in SEGDIG.items()}
out=[]
for k in range(4):
    s = segs(k)
    out.append(inv.get(s, "?"))
print("DIGITS=" + "".join(out))
print("RAW_SEG=" + ",".join(str(segs(k)) for k in range(4)))
