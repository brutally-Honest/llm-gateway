"""What is in a store, for the scripts in test/container. The gateway that uses it is stopped, or it is read only.

  store.py dump <store> <file>    every row of every table, with its columns by name
  store.py kept <store> <file>    exits 1 unless every row of the dump is still there, as it was
  store.py origins <store>        the origins of all calls
  store.py calls <store> <key>    how many calls the session with this key has
  store.py sum <store>            one checksum of the schema version, every row and every other file
"""
import hashlib
import pathlib
import pickle
import sqlite3
import sys

mode, folder = sys.argv[1], pathlib.Path(sys.argv[2])


def tables(db):
    return [r[0] for r in db.execute("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'")]


def rows(db, table, columns):
    names = ", ".join('"%s"' % c for c in columns)
    return set(db.execute(f'SELECT {names} FROM "{table}"'))


def columns(db, table):
    return [r[1] for r in db.execute(f'PRAGMA table_info("{table}")')]


db = sqlite3.connect(f"file:{folder}/gateway.db?mode=ro", uri=True)
if mode == "dump":
    blobs = sorted(str(p.relative_to(folder)) for p in (folder / "blobs").rglob("*") if p.is_file())
    kept = {t: (columns(db, t), rows(db, t, columns(db, t))) for t in tables(db)}
    pathlib.Path(sys.argv[3]).write_bytes(pickle.dumps((kept, blobs)))
    print({t: len(r) for t, (_, r) in kept.items()}, len(blobs), "blobs")
elif mode == "kept":
    kept, blobs = pickle.loads(pathlib.Path(sys.argv[3]).read_bytes())
    lost = {t: len(r - rows(db, t, c)) for t, (c, r) in kept.items()}
    gone = [b for b in blobs if not (folder / b).is_file()]
    print("rows lost or changed:", lost, "blobs gone:", len(gone))
    sys.exit(bool(gone or any(lost.values())))
elif mode == "origins":
    print(*sorted(r[0] for r in db.execute("SELECT DISTINCT origin FROM exchanges")))
elif mode == "sum":
    # Not the bytes of gateway.db: opening it moves what is in gateway.db-wal over.
    h = hashlib.sha256(repr(db.execute("PRAGMA user_version").fetchone()).encode())
    for t in sorted(tables(db)):
        h.update(repr((t, sorted(map(repr, rows(db, t, columns(db, t)))))).encode())
    for p in sorted(p for p in folder.rglob("*") if p.is_file() and not p.name.startswith("gateway.db")):
        h.update(str(p.relative_to(folder)).encode() + p.read_bytes())
    print(h.hexdigest())
elif mode == "calls":
    print(db.execute("SELECT count(*) FROM exchanges WHERE session_key = ?", (sys.argv[3],)).fetchone()[0])
