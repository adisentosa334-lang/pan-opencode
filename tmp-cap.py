import sys

path = sys.argv[1]
raw = open(path, "rb").read().decode("utf-8", "replace")
lines = raw.replace("\r\n", "\n").split("\n")
idx = None
for i, l in enumerate(lines):
    if "type the numbers" in l:
        idx = i
if idx is None:
    print("NO_CAPTCHA; last:", lines[-3:]); sys.exit(2)

# art = 5 rows above prompt, top->bottom
rows = [lines[idx-5+k].ljust(30, " ") for k in range(5)]

def ch(r, c):
    return rows[r][c] if c < len(rows[r]) else " "

# 7-seg sets
SEG = {
    "0": {"T","UL","UR","LL","LR","B"},
    "1": {"UR","LR"},
    "2": {"T","UL","M","LR","B"},
    "3": {"T","UL","M","UR","LR","B"},
    "4": {"UL","UR","M","LR"},
    "5": {"T","UL","M","LR","B"},
    "6": {"T","UL","M","LL","LR","B"},
    "7": {"T","UR","LR"},
    "8": {"T","UL","UR","M","LL","LR","B"},
    "9": {"T","UL","UR","M","LR","B"},
}

def read_cell(left):
    # digit occupies cols left..left+2 ; horiz test uses center, verticals exact
    s = set()
    if ch(0, left+1) == "*" or ch(0, left) == "*" or ch(0, left+2) == "*": s.add("T")
    if ch(1, left)   == "*": s.add("UL")
    if ch(1, left+2) == "*": s.add("UR")
    if ch(2, left+1) == "*" or ch(2, left) == "*" or ch(2, left+2) == "*": s.add("M")
    if ch(3, left)   == "*": s.add("LL")
    if ch(3, left+2) == "*": s.add("LR")
    if ch(4, left+1) == "*" or ch(4, left) == "*" or ch(4, left+2) == "*": s.add("B")
    return s

# digit templates as a 3-wide cell
TMPL = {
    "0": "###|# #|# #|# #|###",
    "1": "   |  #|   |  #|   ",
    "2": "###|  #|###|# #|###",
    "3": "###|  #|###|  #|###",
    "4": "# #|# #|###|  #|  #",
    "5": "###|# #|###|  #|###",
    "6": "###|# #|###|# #|###",
    "7": "###|  #|   |  #|   ",
    "8": "###|# #|###|# #|###",
    "9": "###|# #|###|  #|###",
}
def cell3(d):
    s = set()
    m = {
        "T": TMPL[d][0:3] == "###" or TMPL[d][0:3]=="# #",
        "UL": TMPL[d][5:7] == "# #", "UR": TMPL[d][5:8] == "# #",
    }
    # simpler: map to segment set directly
    return SEG[d]

def mismatch(a, b):
    return len(a ^ b)

# Try strides 4..7, offsets 0..stride-1, 4 digits, 3-wide cells
best = []
for stride in range(4, 8):
    for off in range(stride):
        digits = []
        total = 0
        ok = True
        for d in range(4):
            left = off + d*stride
            if left+2 > 29:
                ok = False; break
            s = read_cell(left)
            best_digit = min(SEG, key=lambda k: mismatch(s, SEG[k]))
            m = mismatch(s, SEG[best_digit])
            total += m
            digits.append(best_digit)
        if ok:
            best.append((total, off, stride, "".join(digits)))

best.sort()
print("CANDIDATES (score,off,stride,digits):")
for b in best[:6]:
    print(" ", b)
print("PICK=" + (best[0][3] if best else "?"))
