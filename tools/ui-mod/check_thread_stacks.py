#!/usr/bin/env python3
"""check_thread_stacks.py CALLGRAPH.ci: the threads of the hook have room for the deepest path of our code, and room to spare.

The hook starts its threads with a small stack (HOOK_THREAD_STACK, engine_ui_hook.c): Engine locks all of it. A thread that runs over
its end takes Engine down, so this is an upper bound, not a measurement. CALLGRAPH.ci comes from gcc -fcallgraph-info=su. Functions
that can call each other in a circle count as one lump with all their frames; the bound is the heaviest path through what is left,
which is more than any real path takes. RESERVE stands for what is not in the graph: the thread's TLS, the guard page and the
frames of libc and of Qt's postEvent. No thread may reach SQLite, ALSA or the resolver, whose depth nobody has bounded.
"""
import re
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
RESERVE = 64 * 1024
FORBIDDEN = re.compile(r"^(sqlite3_|snd_|getaddrinfo|gethostby|dlopen)")


def graph(text):
    """(name of each node, its frame in bytes, its calls, nodes whose frame grows at run time)"""
    name, frame, calls, growing = {}, {}, {}, set()
    for line in text.splitlines():
        node = re.match(r'node: \{ title: "([^"]*)" label: "([^"]*)"', line)
        if node:
            name[node[1]] = node[2].split("\\n")[0]
            size = re.search(r"(\d+) bytes \((\w+)", node[2])
            frame[node[1]] = int(size[1]) if size else 0
            if size and size[2] != "static":
                growing.add(node[1])
        edge = re.match(r'edge: \{ sourcename: "([^"]*)" targetname: "([^"]*)"', line)
        if edge:
            calls.setdefault(edge[1], set()).add(edge[2])
            for end in (edge[1], edge[2]):
                name.setdefault(end, end)
    return name, frame, calls, growing


def lumps(calls, start):
    """Strongly connected parts reachable from start, callees first (Tarjan, without recursion)."""
    index, low, stack, on, out = {start: 0}, {start: 0}, [start], {start}, []
    work = [(start, iter(calls.get(start, ())))]
    while work:
        node, rest = work[-1]
        for callee in rest:
            if callee not in index:
                index[callee] = low[callee] = len(index)
                stack.append(callee)
                on.add(callee)
                work.append((callee, iter(calls.get(callee, ()))))
                break
            if callee in on:
                low[node] = min(low[node], index[callee])
        else:
            work.pop()
            if work:
                low[work[-1][0]] = min(low[work[-1][0]], low[node])
            if low[node] == index[node]:
                part = set()
                while node not in part:
                    part.add(stack.pop())
                on -= part
                out.append(part)
    return out


def bound(frame, calls, start):
    """(bytes, the heaviest path as a list of lumps, every function reached)"""
    cost, below, part_of = {}, {}, {}
    for number, part in enumerate(lumps(calls, start)):
        for node in part:
            part_of[node] = number
        next_parts = {part_of[c] for node in part for c in calls.get(node, ()) if part_of[c] != number}
        below[number] = max(next_parts, key=cost.get, default=None)
        cost[number] = sum(frame.get(node, 0) for node in part) + cost.get(below[number], 0)
    path, number = [], part_of[start]
    while number is not None:
        path.append([node for node, at in part_of.items() if at == number])
        number = below[number]
    return cost[part_of[start]], path, set(part_of)


def check(text, roots, stack):
    name, frame, calls, growing = graph(text)
    errors = []
    for root in roots:
        starts = [node for node in name if name[node] == root or name[node].startswith(root + ".")]
        if not starts:
            continue  # not in this build (32-bit only, or left out)
        size, path, reached = bound(frame, calls, starts[0])
        print("%-24s at most %6d bytes of our own code" % (root, size))
        if size + RESERVE > stack:
            shown = " > ".join("+".join("%s %d" % (name[n], frame.get(n, 0)) for n in sorted(part, key=lambda n: -frame.get(n, 0))[:4]) for part in path)
            errors.append("%s can need %d bytes, with %d in reserve its stack of %d is too small: %s" % (root, size, RESERVE, stack, shown))
        errors += ["%s: the frame of %s grows at run time" % (root, name[n]) for n in reached & growing]
        errors += ["%s reaches %s, whose depth is not bounded" % (root, name[n]) for n in reached if FORBIDDEN.match(name[n])]
    return errors


def main(path):
    source = "".join((HERE / f).read_text() for f in ("engine_ui_hook.c", "library_analyze.h"))
    roots = sorted(set(re.findall(r"\bstart_thread\((\w+)\)", source)))
    factors = re.search(r"enum \{ HOOK_THREAD_STACK = (\d+) \* 1024 \};", source)
    if not roots or not factors:
        sys.exit("no thread or no HOOK_THREAD_STACK found in engine_ui_hook.c")
    errors = check(Path(path).read_text(), roots, int(factors[1]) * 1024)
    for error in errors:
        print("FAIL " + error, file=sys.stderr)
    return 1 if errors else 0


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    sys.exit(main(sys.argv[1]))
