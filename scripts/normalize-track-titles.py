#!/usr/bin/env python3
"""Move leading track numbers out of track titles in the SQLite database.

Some rips store "01.七里香" or "01 七里香" in the title tag even though the
track number is a separate property. The web UI already prints track_no, so
those rows render as "1. 01.七里香". This script rewrites only the database:

    title     -> title without the numeric prefix
    sort_title-> same cleaned title
    track_no  -> existing value, or the prefix when track_no was 0

Audio files and their tags are never touched. The scanner applies the same
split (libraryfs.SplitTrackTitle) when it reads tags, so a rescan keeps the
cleaned titles instead of restoring the numbers.

Run it inside the app container:

    docker exec -i mingyu-server python3 - --apply < scripts/normalize-track-titles.py

Without --apply it only prints what would change.
"""

import argparse
import re
import sqlite3
from datetime import datetime, timezone

DOTTED = re.compile(r"^(\d{1,3})[.、．]\s*(\S.*)$")
SPACED = re.compile(r"^(\d{1,3})\s+(\S.*)$")


def split_title(title: str, track_no: int) -> tuple[int, str]:
    """Mirror libraryfs.SplitTrackTitle."""
    match = DOTTED.match(title)
    if match:
        rest = match.group(2)
        if not ("0" <= rest[0] <= "9"):
            return int(match.group(1)), rest

    match = SPACED.match(title)
    if match:
        number = int(match.group(1))
        rest = match.group(2)
        if track_no and number == track_no and (
            title.startswith("0") or ord(rest[0]) > 127
        ):
            return number, rest
    return 0, title


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--db", default="/data/mingyu.db")
    parser.add_argument("--apply", action="store_true", help="write changes")
    parser.add_argument("--limit", type=int, default=20, help="rows to preview")
    args = parser.parse_args()

    db = sqlite3.connect(args.db)
    rows = db.execute(
        "select id, title, track_no from track where file_path <> ''"
    ).fetchall()

    updates = []
    conflicts = []
    for track_id, title, track_no in rows:
        number, cleaned = split_title(title, track_no or 0)
        if number == 0 or cleaned == title:
            continue
        if track_no and number != track_no:
            conflicts.append((track_id, title, track_no, number))
        updates.append((cleaned, track_no or number, track_id, title))

    print(f"tracks: {len(rows)}")
    print(f"to update: {len(updates)}")
    if conflicts:
        print(f"prefix/track_no mismatches kept as-is: {len(conflicts)}")
        for row in conflicts[:10]:
            print("  conflict", row)

    for cleaned, number, track_id, title in updates[: max(args.limit, 0)]:
        print(f"  {title!r} -> {cleaned!r} (track {number})")

    if not args.apply:
        print("dry run, pass --apply to write")
        return

    now = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    with db:
        db.executemany(
            "update track set title = ?, sort_title = ?, track_no = ?,"
            " updated_at = ? where id = ?",
            [(cleaned, cleaned, number, now, track_id)
             for cleaned, number, track_id, _ in updates],
        )
    print(f"updated {len(updates)} rows")


if __name__ == "__main__":
    main()
