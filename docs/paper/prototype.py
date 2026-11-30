#!/usr/bin/env python3
"""Prototype for the paper "Delegation, Not Compilation".

It works one example through, the deploy-window rule over 2,016 cases:

  1. tabulate a piece of code on every case;
  2. find which regularities (licenses) hold in its behavior;
  3. compute a certificate set: cases whose answers, under the licenses,
     determine the whole table;
  4. simulate a person with a hidden intent reviewing that certificate,
     and compare with asking only where four sampled readings disagree;
  5. show that code restricted to comparisons can be checked on a finite
     set of regions and that the result holds for every minute of the day.

Standard library only.  Run:  python3 prototype.py
"""
import ast
import itertools
from collections import defaultdict

# ------------------------------------------------------------------ scope

DAYS = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"]
FREEZE = [False, True]
ROLES = ["admin", "engineer", "contractor"]
TIMES = ["%02d:%02d" % (h, m) for h in range(24) for m in (0, 30)]
FACTORS = ["day", "freeze", "role", "time"]
VALUES = [DAYS, FREEZE, ROLES, TIMES]
DAY, FRZ, ROLE, TIME = 0, 1, 2, 3

# Listing order: day, then freeze, then role, then time.
CELLS = list(itertools.product(*[range(len(v)) for v in VALUES]))

# Orders used by licenses, from low to high.
ORDER = {
    ROLE: [2, 1, 0],            # contractor < engineer < admin
    FRZ: [1, 0],                # a freeze is the less permissive setting
    TIME: list(range(len(TIMES))),
}


def case_number(c):
    return ((c[0] * 2 + c[1]) * 3 + c[2]) * 48 + c[3]


def as_input(c):
    return {FACTORS[i]: VALUES[i][c[i]] for i in range(4)}


def show(c):
    return "%s %s %-10s %s" % (DAYS[c[0]], "freeze   " if c[1] else "no-freeze",
                               ROLES[c[2]], TIMES[c[3]])


def with_value(c, f, v):
    lst = list(c)
    lst[f] = v
    return tuple(lst)


def tabulate(fn):
    return {c: bool(fn(as_input(c))) for c in CELLS}


# ------------------------------------------------------- code and intents

WEEKDAYS = {"Mon", "Tue", "Wed", "Thu", "Fri"}


def reading(admin_ignores_freeze, close_inclusive):
    def fn(x):
        if x["role"] == "admin":
            return True if admin_ignores_freeze else not x["freeze"]
        if x["role"] == "engineer":
            t = x["time"]
            closed = t <= "17:00" if close_inclusive else t < "17:00"
            return x["day"] in WEEKDAYS and not x["freeze"] and "09:00" <= t and closed
        return False
    return fn


R1 = reading(True, False)    # admins ignore a freeze, 17:00 closed
R2 = reading(False, False)   # a freeze stops admins, 17:00 closed
R3 = reading(True, True)     # admins ignore a freeze, 17:00 open
R4 = reading(False, True)    # a freeze stops admins, 17:00 open


def code_b(x):
    """The shorter, wrong implementation: anyone not an admin is an engineer."""
    if x["freeze"]:
        return False
    if x["role"] == "admin":
        return True
    return x["day"] in WEEKDAYS and "09:00" <= x["time"] < "17:00"


def variant(change):
    """Intents that differ from reading 2 in one respect."""
    def fn(x):
        r, d, t, fz = x["role"], x["day"], x["time"], x["freeze"]
        if change == "contractors deploy like engineers" and r == "contractor":
            return R2(dict(x, role="engineer"))
        if change == "engineers have a lunch break 12:00-13:00" and r == "engineer":
            return R2(x) and t not in ("12:00", "12:30")
        if change == "engineers stop at 15:00 on Fridays" and r == "engineer" and d == "Fri":
            return R2(x) and t < "15:00"
        if change == "Saturday is a working day" and r == "engineer" and d == "Sat":
            return R2(dict(x, day="Mon"))
        if change == "the window opens at 08:00" and r == "engineer":
            return d in WEEKDAYS and not fz and "08:00" <= t < "17:00"
        if change == "the window closes at 18:00" and r == "engineer":
            return d in WEEKDAYS and not fz and "09:00" <= t < "18:00"
        if change == "admins in a freeze only in working hours" and r == "admin" and fz:
            return d in WEEKDAYS and "09:00" <= t < "17:00"
        if change == "engineers never deploy on Fridays" and r == "engineer" and d == "Fri":
            return False
        if change == "admins never deploy on weekends" and r == "admin" and d not in WEEKDAYS:
            return False
        if change == "nobody deploys from 00:00 to 05:00" and t < "05:00":
            return False
        return R2(x)
    return fn


VARIANTS = [
    "contractors deploy like engineers",
    "engineers have a lunch break 12:00-13:00",
    "engineers stop at 15:00 on Fridays",
    "Saturday is a working day",
    "the window opens at 08:00",
    "the window closes at 18:00",
    "admins in a freeze only in working hours",
    "engineers never deploy on Fridays",
    "admins never deploy on weekends",
    "nobody deploys from 00:00 to 05:00",
]

# ---------------------------------------------------------------- licenses


def is_interval(bools):
    pos = [i for i, b in enumerate(bools) if b]
    return not pos or all(bools[i] for i in range(pos[0], pos[-1] + 1))


class License:
    """A structural statement.  It names no outcome.

    eq:    pairs of cells that must have the same outcome
    imp:   pairs (a, b): if a is allowed then b is allowed
    lines: sequences of cells whose allowed members must be consecutive
    """

    def __init__(self, kind, text, eq=(), imp=(), lines=(), guard=None, dims=()):
        self.kind, self.text = kind, text
        self.eq, self.imp, self.lines = list(eq), list(imp), list(lines)
        self.guard, self.dims = guard or {}, frozenset(dims)

    def holds(self, T):
        return (all(T[a] == T[b] for a, b in self.eq)
                and all((not T[a]) or T[b] for a, b in self.imp)
                and all(is_interval([T[c] for c in line]) for line in self.lines))


def in_guard(c, guard):
    return all(c[f] in vals for f, vals in guard.items())


def guard_text(guard):
    if not guard:
        return "always"
    parts = []
    for f in sorted(guard):
        vals = sorted(guard[f])
        if f == FRZ:
            parts.append("there is a freeze" if vals == [1] else "there is no freeze")
        elif f == ROLE:
            parts.append("the role is " + "/".join(ROLES[v] for v in vals))
        elif f == DAY:
            parts.append("the day is " + "/".join(DAYS[v] for v in vals))
    return "when " + " and ".join(parts)


def interchangeable(f, block):
    block = sorted(block)
    eq = [(c, with_value(c, f, b)) for a, b in zip(block, block[1:])
          for c in CELLS if c[f] == a]
    text = "%s are interchangeable" % ", ".join(str(VALUES[f][v]) for v in block)
    return License("interchangeable", text, eq=eq)


def monotone(f, text):
    order = ORDER[f]
    imp = [(c, with_value(c, f, hi)) for lo, hi in zip(order, order[1:])
           for c in CELLS if c[f] == lo]
    return License("monotone", text, imp=imp)


def irrelevant(dims, guard):
    eq = []
    for c in CELLS:
        if in_guard(c, guard):
            for f in dims:
                if c[f] + 1 < len(VALUES[f]):
                    eq.append((c, with_value(c, f, c[f] + 1)))
    text = "%s, %s do%s not matter" % (
        guard_text(guard), " and ".join(FACTORS[f] for f in sorted(dims)),
        "es" if len(dims) == 1 else "")
    return License("irrelevant", text, eq=eq, guard=guard, dims=dims)


def interval(f, guard):
    lines = [[with_value(c, f, v) for v in range(len(VALUES[f]))]
             for c in CELLS if c[f] == 0 and in_guard(c, guard)]
    text = "%s, the allowed %ss form one interval" % (guard_text(guard), FACTORS[f])
    return License("interval", text, lines=lines, guard=guard)


def discover(T):
    """All licenses of the library that hold in table T."""
    found = []
    # Values of an unordered factor that behave alike.
    sig = defaultdict(list)
    for v in range(len(DAYS)):
        key = tuple(T[with_value(c, DAY, v)] for c in CELLS if c[DAY] == 0)
        sig[key].append(v)
    blocks = [frozenset(b) for b in sig.values()]
    for b in blocks:
        if len(b) > 1:
            found.append(interchangeable(DAY, b))
    # Order regularities.
    for lic in (monotone(ROLE, "a more privileged role never has fewer permissions"),
                monotone(FRZ, "a freeze never adds a permission")):
        if lic.holds(T):
            found.append(lic)
    # Under a guard, some factors do not matter.
    role_choices = [None] + [frozenset([v]) for v in range(len(ROLES))]
    frz_choices = [None] + [frozenset([v]) for v in range(2)]
    day_choices = [None] + (blocks if len(blocks) > 1 else [])
    guards = []
    for rc, fc, dc in itertools.product(role_choices, frz_choices, day_choices):
        guard = {}
        if rc is not None:
            guard[ROLE] = rc
        if fc is not None:
            guard[FRZ] = fc
        if dc is not None:
            guard[DAY] = dc
        guards.append(guard)
        free = [f for f in range(4) if f not in guard]
        dims = [f for f in free if irrelevant([f], guard).holds(T)]
        if dims:
            found.append(irrelevant(dims, guard))
    # Allowed times form an interval.
    whole = interval(TIME, {})
    if whole.holds(T):
        found.append(whole)
    else:
        for guard in guards:
            if guard and interval(TIME, guard).holds(T):
                found.append(interval(TIME, guard))
    return found


def weaker(g2, g):
    """Guard g2 covers every case that guard g covers."""
    return all(f in g and g[f] <= g2[f] for f in g2)


def drop_dominated(licenses):
    """Remove an 'irrelevant' or 'interval' license implied by a more general one."""
    out = []
    for a in licenses:
        dominated = False
        for b in licenses:
            if a is b or a.kind != b.kind or a.kind not in ("irrelevant", "interval"):
                continue
            if weaker(b.guard, a.guard) and a.dims <= b.dims and (
                    a.guard != b.guard or a.dims != b.dims):
                dominated = True
                break
        if not dominated:
            out.append(a)
    return out


# ----------------------------------------------------------------- closure


class Conflict(Exception):
    pass


class Compiled:
    """Licenses compiled to classes of cells, implications and lines."""

    def __init__(self, licenses):
        parent = {c: c for c in CELLS}

        def find(x):
            while parent[x] != x:
                parent[x] = parent[parent[x]]
                x = parent[x]
            return x

        for lic in licenses:
            for a, b in lic.eq:
                ra, rb = find(a), find(b)
                if ra != rb:
                    parent[max(ra, rb)] = min(ra, rb)
        ids = {}
        self.cls = {}
        self.members = defaultdict(list)
        for c in CELLS:
            k = ids.setdefault(find(c), len(ids))
            self.cls[c] = k
            self.members[k].append(c)
        self.n = len(ids)
        self.imp = sorted({(self.cls[a], self.cls[b]) for lic in licenses
                           for a, b in lic.imp if self.cls[a] != self.cls[b]})
        lines = {tuple(self.cls[c] for c in line) for lic in licenses for line in lic.lines}
        self.lines = sorted(line for line in lines if len(set(line)) > 1)

    def closure(self, decided):
        """Everything that follows from the decided classes.  Sound, by unit propagation."""
        val = [None] * self.n
        for k, v in decided.items():
            val[k] = v
        changed = [True]

        def put(k, v):
            if val[k] is None:
                val[k] = v
                changed[0] = True
            elif val[k] != v:
                raise Conflict(k)

        while changed[0]:
            changed[0] = False
            for a, b in self.imp:
                if val[a] is True:
                    put(b, True)
                if val[b] is False:
                    put(a, False)
            for line in self.lines:
                tpos = [i for i, k in enumerate(line) if val[k] is True]
                if not tpos:
                    continue
                lo, hi = tpos[0], tpos[-1]
                for i in range(lo, hi + 1):
                    put(line[i], True)
                below = [i for i in range(lo) if val[line[i]] is False]
                if below:
                    for i in range(below[-1]):
                        put(line[i], False)
                above = [i for i in range(hi + 1, len(line)) if val[line[i]] is False]
                if above:
                    for i in range(above[0] + 1, len(line)):
                        put(line[i], False)
        return val

    def table(self, T):
        tc = [T[self.members[k][0]] for k in range(self.n)]
        for k in range(self.n):
            assert all(T[c] == tc[k] for c in self.members[k]), "table breaks a license"
        return tc

    def consistent(self, tc):
        return (all((not tc[a]) or tc[b] for a, b in self.imp)
                and all(is_interval([tc[k] for k in line]) for line in self.lines))

    def free_classes(self, T):
        """Classes that can be flipped alone and still obey every license.

        Every certificate set must contain each of them: a lower bound."""
        tc = self.table(T)
        out = []
        for k in range(self.n):
            tc[k] = not tc[k]
            if self.consistent(tc):
                out.append(k)
            tc[k] = not tc[k]
        return out


def certificate(T, comp):
    """A set of classes whose outcomes, taken from T, determine all of T.

    Returns (classes, lower_bound).  The set is irredundant; it is a minimum
    when its size equals the lower bound."""
    tc = comp.table(T)
    free = comp.free_classes(T)
    chosen = {k: tc[k] for k in free}
    val = comp.closure(chosen)
    while any(v is None for v in val):
        best, best_gain = None, -1
        for k in range(comp.n):
            if val[k] is not None:
                continue
            trial = comp.closure({**chosen, k: tc[k]})
            gain = sum(len(comp.members[j]) for j in range(comp.n) if trial[j] is not None)
            if gain > best_gain:
                best, best_gain = k, gain
        chosen[best] = tc[best]
        val = comp.closure(chosen)
    assert val == tc, "closure disagrees with the table"
    for k in sorted(chosen):
        if k in free:
            continue
        trial = {j: v for j, v in chosen.items() if j != k}
        if all(v is not None for v in comp.closure(trial)):
            chosen = trial
    return sorted(chosen), len(free)


def prune(T, licenses):
    """Drop licenses that do not make the certificate smaller."""
    licenses = list(licenses)
    size = len(certificate(T, Compiled(licenses))[0])
    order = sorted(licenses, key=lambda l: (-len(l.guard), l.kind != "irrelevant"))
    for lic in order:
        rest = [x for x in licenses if x is not lic]
        s2 = len(certificate(T, Compiled(rest))[0])
        if s2 <= size:
            licenses, size = rest, s2
    return licenses


# ------------------------------------------------- what the person is shown


def neighbors(c):
    """Cells one change away, with the factor that changed."""
    out = []
    for d in range(len(DAYS)):
        if d != c[DAY]:
            out.append((DAY, with_value(c, DAY, d)))
    for f in (FRZ, ROLE, TIME):
        order = ORDER[f]
        p = order.index(c[f])
        for q in (p - 1, p + 1):
            if 0 <= q < len(order):
                out.append((f, with_value(c, f, order[q])))
    return out


def contrast_options(T, comp):
    """Every pair of cases one change apart with different outcomes, grouped by kind.

    Two flips are of the same kind when they change the same factor between the
    same two segments.  A segment is a class, or a run of same-outcome classes
    that are consecutive on an interval line."""
    seg = list(range(comp.n))

    def find(x):
        while seg[x] != x:
            seg[x] = seg[seg[x]]
            x = seg[x]
        return x

    tc = comp.table(T)
    for line in comp.lines:
        for a, b in zip(line, line[1:]):
            if tc[a] == tc[b]:
                ra, rb = find(a), find(b)
                if ra != rb:
                    seg[max(ra, rb)] = min(ra, rb)
    options = defaultdict(list)
    for c in CELLS:
        for f, d in neighbors(c):
            if T[c] != T[d] and case_number(c) < case_number(d):
                options[(f, frozenset((find(comp.cls[c]), find(comp.cls[d]))))].append((c, d))
    return options


def pair_key(p):
    return (case_number(p[0]), case_number(p[1]))


def contrast_pairs(T, comp):
    """One pair per kind: the eligible pair with the lowest case numbers.

    The choice is arbitrary.  review() also reports what holds for every choice."""
    return sorted((min(v, key=pair_key) for v in contrast_options(T, comp).values()),
                  key=pair_key)


def representative(T, comp, k, prefer):
    """The member of class k to show: one already on screen, else one at a boundary."""
    members = comp.members[k]
    shown = [c for c in members if c in prefer]
    if shown:
        return min(shown, key=case_number)
    return max(members, key=lambda c: (sum(T[d] != T[c] for _, d in neighbors(c)),
                                       -case_number(c)))


def review_surface(T, licenses):
    comp = Compiled(licenses)
    cert, bound = certificate(T, comp)
    pairs = contrast_pairs(T, comp)
    on_screen = {c for p in pairs for c in p}
    cert_cells = [representative(T, comp, k, on_screen) for k in cert]
    return comp, cert, bound, cert_cells, pairs


# -------------------------------------------------------------- simulations


def printout_rows(n, k=5):
    """The rows that stage 3 of reliance shows the maintainer before adoption:
    up to k of the n covered cases, spread from the first to the last."""
    k = min(k, n)
    if k <= 1:
        return list(range(k))
    return [(2 * i * (n - 1) + (k - 1)) // (2 * (k - 1)) for i in range(k)]


def baseline(readings, intent):
    """Ask only where the sampled readings disagree, first such case first."""
    alive = list(range(len(readings)))
    asked = []
    while len(alive) > 1:
        q = next((c for c in CELLS if len({readings[k][c] for k in alive}) > 1), None)
        if q is None:
            break
        asked.append(q)
        alive = [k for k in alive if readings[k][q] == intent[q]]
    return alive[0], asked


def review(code, intent, shown_licenses, faithful):
    """A person with a hidden intent reviews code by its licenses and cases.

    The person is shown shown_licenses and accepts or rejects each one.
    faithful: they accept a license only if their intent obeys it.
    Otherwise they accept every one."""
    endorsed = [l for l in shown_licenses if (not faithful) or l.holds(intent)]
    comp, cert, bound, cert_cells, pairs = review_surface(code, endorsed)
    options = contrast_options(code, comp)

    def reveals(c):
        return code[c] != intent[c]

    cert_only = set(cert_cells)
    shown = cert_only | {c for p in pairs for c in p}
    unseen = [c for c in CELLS if c not in shown]
    cert_always = any(all(reveals(c) for c in comp.members[k]) for k in cert)
    cert_some = any(any(reveals(c) for c in comp.members[k]) for k in cert)
    pair_always = any(all(reveals(a) or reveals(b) for a, b in v) for v in options.values())
    pair_some = any(any(reveals(a) or reveals(b) for a, b in v) for v in options.values())
    return {
        "licenses": len(endorsed),
        "cert": len(cert),
        "bound": bound,
        "shown": len(shown),
        "caught_cert": any(reveals(c) for c in cert_only),
        "cert_wrong": sum(reveals(c) for c in cert_only),
        "caught": any(reveals(c) for c in shown),
        "always": cert_always or pair_always,
        "some": cert_some or pair_some,
        "wrong": sum(reveals(c) for c in CELLS),
        "eps": (sum(reveals(c) for c in unseen) / len(unseen)) if unseen else 0.0,
    }


def support(T, licenses, cert_cells, target):
    """One minimal set of decisions and licenses on which the target cell rests."""
    def determined(lics, cells):
        comp = Compiled(lics)
        val = comp.closure({comp.cls[c]: T[c] for c in cells})
        return val[comp.cls[target]] is not None
    cells, lics = list(cert_cells), list(licenses)
    for c in list(cells):
        rest = [x for x in cells if x != c]
        if determined(lics, rest):
            cells = rest
    for l in list(lics):
        rest = [x for x in lics if x is not l]
        if determined(rest, cells):
            lics = rest
    return cells, lics


# ------------------------------------------------- regions on a dense scale

MINUTES = ["%02d:%02d" % (h, m) for h in range(24) for m in range(60)]

CODE_A = 'def run(t):\n    return "09:00" <= t and t < "17:00"\n'
CODE_B = 'def run(t):\n    return "09:00" <= t and t <= "16:30"\n'
CODE_C = 'def run(t):\n    return "09:00" <= t and t < "16:45"\n'


def comparison_literals(src, var="t"):
    """The literals that `var` is compared with, and whether it is used in no other way."""
    tree = ast.parse(src)
    literals, uses_in_compare = set(), 0
    for node in ast.walk(tree):
        if isinstance(node, ast.Compare):
            operands = [node.left] + node.comparators
            names = [o for o in operands if isinstance(o, ast.Name) and o.id == var]
            others = [o for o in operands if not (isinstance(o, ast.Name) and o.id == var)]
            if names and all(isinstance(op, (ast.Lt, ast.LtE, ast.Eq, ast.GtE, ast.Gt))
                             for op in node.ops) and all(isinstance(o, ast.Constant) and isinstance(o.value, str)
                             for o in others):
                uses_in_compare += len(names)
                literals.update(o.value for o in others)
    all_uses = sum(isinstance(n, ast.Name) and n.id == var and isinstance(n.ctx, ast.Load)
                   for n in ast.walk(tree))
    return sorted(literals), all_uses == uses_in_compare


def regions(thresholds):
    """Each threshold alone, and each gap between thresholds, as lists of minutes."""
    out, start = [], 0
    for th in sorted(thresholds):
        i = MINUTES.index(th)
        if i > start:
            out.append(MINUTES[start:i])
        out.append([th])
        start = i + 1
    if start < len(MINUTES):
        out.append(MINUTES[start:])
    return out


def load(src):
    env = {}
    exec(src, env)                       # the two sources above, nothing else
    return env["run"]


def line_closure(decided):
    """Closure on one line of minutes under 'the allowed times form one interval'."""
    val = {m: decided.get(m) for m in MINUTES}
    tpos = [i for i, m in enumerate(MINUTES) if val[m] is True]
    if tpos:
        lo, hi = tpos[0], tpos[-1]
        for i in range(lo, hi + 1):
            val[MINUTES[i]] = True
        below = [i for i in range(lo) if val[MINUTES[i]] is False]
        if below:
            for i in range(below[-1]):
                val[MINUTES[i]] = False
        above = [i for i in range(hi + 1, len(MINUTES)) if val[MINUTES[i]] is False]
        if above:
            for i in range(above[0] + 1, len(MINUTES)):
                val[MINUTES[i]] = False
    return val


# --------------------------------------------------------------------- main


def describe(name, T):
    pool = discover(T)
    lics = prune(T, drop_dominated(pool))
    comp, cert, bound, cert_cells, pairs = review_surface(T, lics)
    shown = set(cert_cells) | {c for p in pairs for c in p}
    print("%-28s allowed %4d  licenses %2d  certificate %2d (lower bound %2d)  "
          "contrast pairs %2d  cases shown %2d" % (
              name, sum(T.values()), len(lics), len(cert), bound, len(pairs), len(shown)))
    return pool, lics, comp, cert, cert_cells, pairs


def main():
    tables = {"reading 1": tabulate(R1), "reading 2": tabulate(R2),
              "reading 3": tabulate(R3), "reading 4": tabulate(R4),
              "code b (contractor bug)": tabulate(code_b)}
    readings = [tables["reading %d" % i] for i in (1, 2, 3, 4)]
    print("Cases in scope: %d" % len(CELLS))
    print("Cases on which the four readings disagree: %d" % sum(
        len({r[c] for r in readings}) > 1 for c in CELLS))

    print("\n== 1. Licenses and certificates found from each table ==")
    info = {name: describe(name, T) for name, T in tables.items()}

    code = tables["reading 2"]
    pool, lics, comp, cert, cert_cells, pairs = info["reading 2"]
    print("\n== 2. What a reviewer of code that implements reading 2 is shown ==")
    print("Licenses:")
    for lic in lics:
        print("  - " + lic.text)
    print("Certificate cases:")
    for c in sorted(cert_cells, key=case_number):
        print("  case %4d  %s -> %s" % (case_number(c), show(c),
                                        "allowed" if code[c] else "refused"))
    print("Contrast pairs (one change flips the outcome):")
    for a, b in pairs:
        print("  %s -> %-7s | %s -> %s" % (show(a), "allowed" if code[a] else "refused",
                                          show(b), "allowed" if code[b] else "refused"))

    print("\n== 3. Assumptions against effort, for reading 2 (the seven licenses) ==")
    print("  %-46s certificate %4d" % ("no licenses", len(CELLS)))
    acc = []
    for kind, label in (("interchangeable", "+ weekdays are interchangeable"),
                        ("monotone", "+ the role order"),
                        ("interval", "+ allowed times form one interval"),
                        ("irrelevant", "+ the four 'does not matter' licenses")):
        acc = acc + [l for l in lics if l.kind == kind]
        cert_s, bound_s = certificate(code, Compiled(acc))
        print("  %-46s certificate %4d  (lower bound %4d)" % (label, len(cert_s), bound_s))
    print("Certificate size when one of the seven is withheld (4 with all seven):")
    for lic in lics:
        rest = [x for x in lics if x is not lic]
        print("  %4d  without: %s" % (len(certificate(code, Compiled(rest))[0]), lic.text))

    print("\n== 4. A person with a hidden intent reviews code that implements reading 2 ==")
    intents = [("reading 2 (the code is right)", tables["reading 2"]),
               ("reading 1", tables["reading 1"]),
               ("reading 3", tables["reading 3"]),
               ("reading 4", tables["reading 4"])]
    intents += [(v, tabulate(variant(v))) for v in VARIANTS]
    adopted, asked = baseline(readings, tables["reading 2"])
    print("Asking only where the four readings disagree: cases %s, then reading %d is adopted" % (
        [case_number(c) for c in asked], adopted + 1))
    rows = [CELLS[i] for i in printout_rows(len(CELLS))]
    print("rows: whether the printout rows of the adopted table (cases %s) show a difference." % (
        [case_number(c) for c in rows]))
    print("A: the person accepts all seven licenses.")
    print("   cert, all: caught by the certificate cases, or by certificate cases and contrast")
    print("   pairs, when the lowest-numbered eligible case of each kind is shown;")
    print("   every, some: caught whichever eligible cases are shown, or for at least one choice;")
    print("   probe: chance that one random unshown case reveals a miss under the first rule.")
    print("B: the person accepts only those of the seven that their intent obeys:")
    print("   licenses accepted, certificate size, certificate cases that disagree with the code.")
    print("%-42s %5s | %-7s %-4s | %-4s %-4s %-5s %-4s %-5s | %8s %5s %8s" % (
        "intent", "cells", "2 asked", "rows", "cert", "all", "every", "some", "probe",
        "accepted", "cert", "disagree"))
    tally = defaultdict(int)
    for name, intent in intents:
        adopted, asked = baseline(readings, intent)
        base_ok = readings[adopted] == intent
        rows_hit = not base_ok and any(readings[adopted][c] != intent[c] for c in rows)
        careless = review(code, intent, lics, faithful=False)
        faithful = review(code, intent, lics, faithful=True)
        assert faithful["caught_cert"] == (faithful["wrong"] > 0), "theorem violated"
        wrong = careless["wrong"]
        if wrong:
            tally["intents"] += 1
            tally["baseline"] += base_ok
            tally["rows"] += rows_hit
            for key in ("caught_cert", "caught", "always", "some"):
                tally[key] += careless[key]
            tally["faithful"] += faithful["caught_cert"]

        def mark(flag):
            return "-" if wrong == 0 else ("yes" if flag else "NO")
        print("%-42s %5d | %-7s %-4s | %-4s %-4s %-5s %-4s %-5s | %8d %5d %8d" % (
            name, wrong, "right" if base_ok else "MISSED",
            "-" if base_ok else ("yes" if rows_hit else "NO"),
            mark(careless["caught_cert"]), mark(careless["caught"]),
            mark(careless["always"]), mark(careless["some"]),
            "-" if wrong == 0 or careless["caught"] else "%.3f" % careless["eps"],
            faithful["licenses"], faithful["cert"], faithful["cert_wrong"]))
    print("Of %d intents that differ from the code: the two reading questions end right for %d,"
          " and the printout rows show a difference for %d more;" % (
              tally["intents"], tally["baseline"], tally["rows"]))
    print("  A: certificate %d, with pairs %d, under every choice %d, under some choice %d;  B: %d" % (
        tally["caught_cert"], tally["caught"], tally["always"], tally["some"], tally["faithful"]))
    print("Cases shown under A: %d" % review(code, code, lics, faithful=False)["shown"])

    print("\n== 5. Reviewing code b (the contractor bug) when the intent is reading 2 ==")
    bug = tables["code b (contractor bug)"]
    pool_b, lics_b, comp_b, cert_b, cert_cells_b, pairs_b = info["code b (contractor bug)"]
    shown_b = set(cert_cells_b) | {c for p in pairs_b for c in p}
    print("Cells where code b differs from the intent: %d" % sum(
        bug[c] != code[c] for c in CELLS))
    for c in sorted(shown_b, key=case_number):
        if bug[c] != code[c]:
            print("  rejected %s: %s -> code says %s" % (
                "certificate case" if c in cert_cells_b else "contrast-pair case",
                show(c), "allowed" if bug[c] else "refused"))
    rejected = [l.text for l in lics_b if not l.holds(code)]
    print("Licenses of code b that the intent does not obey: %d" % len(rejected))
    for t in rejected:
        print("  - " + t)

    print("\n== 6. Why is one cell allowed?  A minimal support ==")
    target = (2, 0, 1, TIMES.index("12:00"))      # Wed, no freeze, engineer, 12:00
    cells, used = support(code, lics, cert_cells, target)
    print("Cell: %s -> %s" % (show(target), "allowed" if code[target] else "refused"))
    for c in cells:
        print("  decision: %s -> %s" % (show(c), "allowed" if code[c] else "refused"))
    for l in used:
        print("  license:  " + l.text)

    print("\n== 7. Minutes instead of half hours: regions from decided points and code literals ==")
    grid = [m for m in MINUTES if m.endswith(":00") or m.endswith(":30")]
    progs = [("A", CODE_A), ("B", CODE_B), ("C", CODE_C)]
    runs = {n: load(src) for n, src in progs}
    lits = {}
    for n, src in progs:
        lits[n], only = comparison_literals(src)
        assert only, "the time is used outside ordering comparisons with literals"
        print("Code %s compares the time with %s; comparison-only: %s" % (n, lits[n], only))
    print("A, B and C agree on all %d half-hour points: %s" % (
        len(grid), all(len({r(m) for r in runs.values()}) == 1 for m in grid)))
    for x, y in (("A", "B"), ("A", "C"), ("B", "C")):
        print("%s and %s differ on %d of the %d minutes" % (
            x, y, sum(runs[x](m) != runs[y](m) for m in MINUTES), len(MINUTES)))
    decided = {"08:30": False, "09:00": True, "16:30": True, "17:00": False}
    val = line_closure(decided)
    th_decided = set(decided)
    th_ab = th_decided | set(lits["A"]) | set(lits["B"])
    thresholds = th_ab | set(lits["C"])
    print("Regions from the decided points alone: %d" % len(regions(th_decided)))
    print("Regions after adding the literals of A and B: %d" % len(regions(th_ab)))
    print("Regions after adding the literals of C: %d, in place of %d minutes" % (
        len(regions(thresholds)), len(MINUTES)))
    regs = regions(thresholds)
    for r in runs.values():
        assert all(len({r(m) for m in reg}) == 1 for reg in regs), "not constant on a region"
    print("All three programs are constant on every region: True")

    def word(b):
        return "open" if b is None else ("allowed" if b else "refused")
    for reg in regs:
        statuses = {val[m] for m in reg}
        assert len(statuses) == 1
        label = reg[0] if len(reg) == 1 else "%s..%s" % (reg[0], reg[-1])
        print("  %-13s contract: %-8s A: %-8s B: %-8s C: %s" % (
            label, word(statuses.pop()), word(runs["A"](reg[0])), word(runs["B"](reg[0])),
            word(runs["C"](reg[0]))))
    scenarios = [("16:31..16:59 is allowed", lambda m: True),
                 ("16:31..16:59 is refused", lambda m: False),
                 ("16:31..16:44 is allowed and 16:45..16:59 is refused", lambda m: m < "16:45")]
    for text, rule in scenarios:
        full = {m: (val[m] if val[m] is not None else (rule(m) if m > "12:00" else False))
                for m in MINUTES}
        assert all(len({full[m] for m in reg}) == 1 for reg in regs)
        by_region = {n: all(r(reg[0]) == full[reg[0]] for reg in regs) for n, r in runs.items()}
        by_minute = {n: all(r(m) == full[m] for m in MINUTES) for n, r in runs.items()}
        assert by_region == by_minute
        print("If the person decides %s (and 08:31..08:59 refused): %s "
              "(%d region checks agree with %d minute checks)" % (
                  text, ", ".join("%s %s" % (n, "accepted" if ok else "rejected")
                                  for n, ok in by_region.items()), len(regs), len(MINUTES)))


if __name__ == "__main__":
    main()
