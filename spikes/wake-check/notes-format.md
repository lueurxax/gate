# How a notebook app stores its notes

A practice document for checking `gate`.

## Goal

The notebook keeps notes on several devices and works offline. It needs a format that survives edits on two devices at the same time, and that people can still read in a plain text editor ten years from now.

## Decisions

1. **One note, one markdown file.** The file name is `<ULID>.md`. The identifier sorts by the time of creation and doesn't depend on the title, so renaming a note doesn't break links.
2. **Metadata in YAML at the top of the file.** The fields are `title`, `created`, `updated`, `tags` and `deleted`. There is no separate database: the index is built from the files and counts as a cache.
3. **Deletion is soft.** A note gets `deleted: true` and stays for another 30 days. This way a device that has been offline for a long time doesn't bring deleted notes back.
4. **Conflicts are not hidden.** If two versions have diverged, a file `<ULID>.conflict-<device>.md` appears next to the note. The app shows both versions and lets the person choose.
5. **Attachments are in the folder `files/`**, each named after the SHA-256 of its content. Identical pictures are stored once.

## Why not another way

- **SQLite, with the database file synced.** It searches fast, but edits on two devices at the same time break the whole file and not one note.
- **A CRDT for every note.** It merges edits by itself, but the file is no longer readable text, and that is the very goal.
- **File names made from titles.** They look nice in a file manager, but links break when a note is renamed, and two equal titles collide.

## Constraints

- Up to 20,000 notes of 4 KB on average, attachments up to 25 MB.
- Building the index from scratch takes no more than 5 seconds on a three-year-old phone.
- Notes sync through any shared folder. Neither the order in which files arrive nor the speed is guaranteed.

## Open questions

1. Are 30 days enough for soft deletion, or should the time count from the last sync of the device that is furthest behind?
2. Is `updated` needed in the metadata? It changes with every edit and creates conflicts by itself. One option is to take the time from the file system, but not every shared folder keeps it.
3. Where should the order of notes be stored if a person has arranged them by hand: in each note, or in a separate file `order.yaml`?
