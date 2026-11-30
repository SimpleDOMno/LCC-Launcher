"""Create a tester checklist with a random token and print its URL.

Usage: python tools/server/new_checklist.py tools/server/checklists/2026-11-12-owner.json [--dir ~/updates/checklists]
"""
from __future__ import annotations

import argparse
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from checklist_store import checklist_url, create_checklist  # noqa: E402


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("file")
    parser.add_argument("--dir", default=str(Path.home() / "updates" / "checklists"))
    parser.add_argument("--base", default="https://updates.example.com")
    args = parser.parse_args(argv)
    cid, token = create_checklist(Path(args.file), Path(args.dir))
    print(checklist_url(cid, token, args.base))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
