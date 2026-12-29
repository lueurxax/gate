"""Moves one report off the old database, for example: move.py returns_by_depot"""
import sys
import time

import db


def move(report, old, new):
    # The depots work on the old database until the end, so go easy on it.
    with old.cursor() as rows:
        rows.execute(db.query(report))
        while batch := rows.fetchmany(2500):
            new.insert(report, batch)
            time.sleep(0.4)


if __name__ == "__main__":
    move(sys.argv[1], db.old(), db.new())
