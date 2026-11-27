#!/usr/bin/env python3
"""Enforce statement coverage, including generated and command source files."""
import sys

total = covered = 0
with open(sys.argv[1]) as profile:
    next(profile)
    for line in profile:
        _, count, hits = line.rsplit(maxsplit=2)
        total += int(count)
        if int(hits):
            covered += int(count)
percent = 100 * covered / total if total else 0
print(f"Go statement coverage: {percent:.2f}% ({covered}/{total}), required >=85%")
sys.exit(0 if total and percent >= 85 else 1)
