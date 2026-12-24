#!/usr/bin/env python3
# Deterministic 7-seg CAPTCHA decoder for windscribe-cli's terminal art.
# Reads the 5 art rows above the "type the numbers" prompt and slides
# 3-wide digit templates across it, scoring against canonical glyphs.
import sys, re

path = sys.argv[1] if len(sys.argv) > 1 else "/tmp/ws-pty.out"
raw = open(path, "rb").read().decode("utf-8", "replace")
lines = raw.replace("\r\n", "\n").split("\n")
idx = None
for i, l in enumerate(lines):
    if "type the numbers" in l:
        idx = i
if idx is None:
    print("NO_CAPTCHA; last:", lines[-3:])
    sys.exit(2)

# art = the 5 rows just above the prompt (top -> bottom)
art = [lines[idx-5+k] for k in range(5)]
# pad to a common width
W = max(len(r) for r in art)
art = [r.ljust(W) for r in art]

# canonical 7-seg glyphs (5 rows x 3 cols), lit = '*'
GLYPH = {
 "0": ["###","# #","   ","# #","###"],
 "1": ["   ","  #","   ","  #","   "],
 "2": ["###","# #","###","  #","###"],
 "3": ["###","  #","###","  #","###"],
 "4": ["   ","# #","###","  #","   "],
 "5": ["###","# #","###","  #","###"],
 "6": ["###","# #","###","# #","###"],
 "7": ["###","  #","   ","  #","   "],
 "8": ["###","# #","###","# #","###"],
 "9": ["###","# #","###","  #","###"],
}

def cell(art, left):
    # 3-wide slice of 5 rows at column `left`
    g = []
    for r in range(5):
        g.append(art[r][left:left+3] if left+3 <= len(art[r]) else art[r][left:] + "   ")
    return g

def dist(a, b):
    d = 0
    for r in range(5):
        for c in range(3):
            if a[r][c] != b[r][c]:
                d += 1
    return d

results = []
maxleft = W - 3
for stride in (3, 4):
    for off in range(0, min(stride, maxleft+1)):
        digits = []
        total = 0
        ok = True
        for d in range(4):
            left = off + d*stride
            if left > maxleft:
                ok = False
                break
            g = cell(art, left)
            best = min(GLYPH, key=lambda k: dist(g, GLYPH[k]))
            dd = dist(g, GLYPH[best])
            total += dd
            digits.append((best, dd))
        if ok:
            s = "".join(x[0] for x in digits)
            per = [x[1] for x in digits]
            # a clean 7-seg render should have low total mismatch
            results.append((total, off, stride, s, per))

results.sort()
print("ART:", art)
print("W=", W)
print("CANDIDATES (total,off,stride,digits,per-digit-mismatches):")
for r in results[:8]:
    print("  ", r)
print("PICK=" + (results[0][3] if results else "?"))
