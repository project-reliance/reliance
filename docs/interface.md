# Gate interface

Stage 1.

This document describes the gate: its commands, its store, and the documents it writes. It builds on the data format in `format.md`. Values, canonical text, hashes, names and the strict decoder are defined there.

The document is written in stages. Each stage is frozen before the code for it is written. A later stage adds sections. It changes the text of an earlier stage only through a change that is listed at the end of this document.

| Stage | Holds |
| --- | --- |
| 1 | The rules for every command, the store, and the commands `version`, `store init` and `store check` |
| 2 | Sources, the runtime for generated code, and building a scope |
| 3 | Agreements for functions: building, decisions, adoption, comparing, artifacts, checks, release and calls |
| 4 | Handlers: sessions and serving |

## 1. Commands in general

### 1.1 The command line

```
reliance COMMAND [--name value]...
```

A command is one or two words, such as `version` or `store check`. After the command words the arguments come in pairs: the name of an option, then its value. The pairs may come in any order. A value is taken as it stands, also when it starts with a hyphen. The form `--name=value` is not accepted. No command takes any other kind of argument.

The command line is wrong when:

- the command is not one of this document;
- a required option is missing;
- an option is given twice;
- a name is not an option of the command;
- a name has no value;
- a value does not have the form that its option requires.

Then the gate writes the record `{"problem":"usage"}` and ends with exit status 2. It reads nothing and changes nothing.

The command `judge` is defined in section 11 of the format document. This section does not change it.

The store path. The option `--store` takes one path. An empty path is a wrong command line. A relative path starts at the working directory of the process. Before the gate uses the path, it cleans it by its spelling alone:

1. Several slashes in a row become one.
2. A part that is `.` is removed.
3. A part that is `..` is removed together with the part before it, unless that part is `..` too.
4. A `..` at the start of a path that begins with a slash is removed.

The cleaned path has no slash at its end, unless it is the one slash. A path that cleans to nothing becomes `.`. The last part of the cleaned path is the store directory, and it must not be a symbolic link. The parts before it are followed as the operating system follows them.

### 1.2 Output

Every command writes exactly one record to standard output: its canonical text, then a line feed. The only exception is a command that writes a stream, and `judge` is the only such command in stage 1.

- When the command did its work, the record is the one this document defines for it, and the exit status is 0.
- Otherwise the record has the field `problem` with one of the fixed reasons of section 1.4, and the exit status is the one given there.

A record has the field `problem` exactly when the exit status is not 0.

The gate prepares the whole record before it writes any of it. If writing to standard output fails, the command ends with exit status 4. Standard output may then hold a part of the record or nothing, and the gate does not try to write another record. A transaction that was complete stays complete.

Standard error carries explanations for people. Nothing depends on its content. The gate writes only printable ASCII and line feeds there. It shows every other byte as an escape, also a byte that comes from a path or from a document.

### 1.3 Exit status

| Exit status | Meaning |
| --- | --- |
| 0 | The command did its work |
| 1 | The gate refused what was asked. No command of stage 1 uses this status |
| 2 | The input cannot be used |
| 3 | The store cannot be used |
| 4 | The machine stopped the work |
| 5 | A fault inside the gate |

### 1.4 Problems

| `problem` | Exit status | When | Other fields of the record |
| --- | --- | --- | --- |
| `usage` | 2 | The command line is wrong (section 1.1) | None |
| `cannot make a store here` | 2 | `store init` cannot use the place it was given (section 3.2) | None |
| `not a store` | 3 | The test of section 2.2 | None |
| `store is not safe` | 3 | The test of section 2.2 | None |
| `store is locked` | 3 | The lock stayed taken (section 2.4) | `holder` |
| `store has faults` | 3 | `store check` found a fault (section 3.3) | `fault_count`, `faults`, `objects` |
| `evidence missing` | 3 | An object that the command needs is absent, is not safe, is too large, or does not match its name (section 2.3) | None |
| `machine failure` | 4 | The operating system reported an error that no other row names: a failed look at an entry, listing, open, read, write or flush | None |
| `gate fault` | 5 | The gate found a fault in itself | None |

When several problems hold, the command reports the first one that its steps meet. The command line is tested before anything else, and the test of section 2.2 comes before any other use of the store.

In this document the owner of an entry is tested against the effective user of the gate process.

### 1.5 Times

A time is a string of exactly 20 characters in the form `2026-12-01T14:02:00Z`: four digits for the year, two each for the month, the day, the hour, the minute and the second, with the separators shown. It is in UTC. It must be a real date and time of day, with a year from 0001 to 9999, an hour from 00 to 23, and a minute and a second from 00 to 59. The gate drops the fraction of a second. It does not round.

## 2. The store

The gate keeps everything in one directory, the store.

### 2.1 Layout

```
store.json     the store document
lock           the lock file
objects/       the objects (section 2.3)
lines/         files that can change. Stage 3 defines them
counts/        files that can change. Stage 3 defines them
cache/         files the gate can make again. The owner may delete them
tmp/           files that are being written
```

The store document is:

```
{"format":1,"type":"store","kind":KIND,"created":TIME}
```

`KIND` is `experiment` or `operator`. It is set when the store is made and never changes. Stage 3 gives the two kinds their meaning. `TIME` is the time at which the store was made.

`store.json` holds exactly the canonical text of the store document, with no byte before or after it.

The gate makes every directory with access for its owner only, mode 0700. It makes every file with read and write access for its owner only, mode 0600.

### 2.2 The test before every command

Every command that takes `--store` runs this test first. The one exception is `store init`, which makes the store.

The gate opens the store directory once and keeps it open until the command ends. It reaches everything in the store from that open directory, one name at a time, and it never follows a symbolic link. Every test of an entry is made on the opened entry itself. So the entry that passed a test is the entry that is used.

The steps run in this order, and the first failure ends the command.

1. If nothing is at the path, or what is there is neither a directory nor a symbolic link, the result is `not a store`. If it is a symbolic link, the result is `store is not safe`.
2. The directory must belong to the effective user, and the group and others must have no access to it of any kind. Otherwise the result is `store is not safe`.
3. If the directory has no entry `store.json`, the result is `not a store`. If that entry is not a regular file, belongs to another user, or can be written by the group or by others, the result is `store is not safe`.
4. The gate reads at most 4,096 bytes from the file it opened in step 3. The file must hold exactly the canonical text of a store document and end there. Otherwise the result is `not a store`.
5. `lock` must be a regular file, and `objects`, `lines`, `counts`, `cache` and `tmp` must be directories. Each must be present, must belong to the effective user, and must not be writable by the group or by others. Otherwise the result is `store is not safe`.

Any other error of the operating system during the test gives `machine failure`.

The test looks at the store directory and at these seven entries. It does not look at the directories above the store.

### 2.3 Objects

An object is a sequence of bytes. Its name is the SHA-256 of those bytes, written as 64 lowercase hex digits. The object with the name `abcd...` is the file `objects/ab/cd...`: a directory named by the first two digits, and in it a file named by the other 62.

An object has at most 67,108,864 bytes. This is the default byte limit of the format document.

Names. The gate builds every file name inside the store itself, from a hash that it computed or checked. No name and no path from a document or from the command line is ever used inside the store. The one path that comes from outside is the store directory.

Reading. To read an object the gate does this:

1. From the open directory `objects` it opens the directory of two digits, and from that the file, each without following a symbolic link.
2. The directory of two digits must be a directory, and the file must be a regular file. Each must belong to the effective user and must not be writable by the group or by others.
3. It reads the file it opened: at most the size limit and one byte more. A file that gives more bytes than the size limit is too large, also when it grew while it was read.
4. It computes the SHA-256 of the bytes it read and compares the result with the name.
5. It uses exactly the bytes it read. It does not open the file again.

If the directory or the file is absent or of the wrong kind, fails the test of step 2, is too large, or does not match its name, the result is `evidence missing`. Any other error of the operating system gives `machine failure`. The gate never gives a weaker answer in place of a missing object.

Writing. The gate writes an object once and never changes it. A write needs the lock (section 2.4).

1. If an object with that name is already there, the gate reads it as described above and writes nothing. If that read gives `evidence missing`, so does the write. The gate never writes over an object and never repairs one.
2. Otherwise it writes the bytes to a new file in `tmp/` and flushes that file to disk.
3. It makes the directory of two digits if it is absent. A directory that is there must pass the test of step 2 of reading.
4. It puts the file in its place with an operation that fails when a file with that name exists.
5. It removes the file from `tmp/` and flushes the directories it changed.

The gate never deletes an object.

### 2.4 The lock and writing

A write to the store happens inside a transaction. A transaction has these steps:

1. The gate takes the lock.
2. It reads the current content of the file that the transaction is going to replace, if there is one, and tests every condition that the change depends on. Work that was prepared before the lock was taken is tested again against what the gate reads now. The command that defines a change also defines the result when its condition no longer holds.
3. It writes and flushes every new object.
4. It replaces at most one file that can change. Stage 3 defines those files.
5. It gives the lock back.

Rules for every transaction:

- A count is changed by reading the latest count under the lock and adding to it.
- When one decision has several parts, the gate stores one object that names all of them, and the one file that is replaced makes the decision visible. So a decision becomes visible as a whole or not at all.
- Objects are flushed to disk before the file that names them is replaced. So a stop at any moment can leave an object that nothing names. It cannot leave a file that names a missing object.
- A failure before the replacement leaves the old file in place. A failure after the replacement gives `machine failure` and can leave the new file visible, complete. Whether the new file survives a loss of power is not certain until the flush of the directory has succeeded.
- After such a failure the gate does not simply repeat a change that adds to what is stored, such as a count. It reads the stored state first.
- A file that can change is replaced as a whole. The gate writes the new content to a file in `tmp/`, flushes it, moves it over the old file in one step, and flushes the directory. A reader sees the old file or the new one, complete.
- The gate holds the lock only for these steps. It does not hold the lock while it runs generated code, builds a table, or waits for a person or for input.
- Reading takes no lock.

The lock is the file `lock`, with an exclusive advisory lock of the operating system on the open file (`flock`).

1. The gate tries to take the lock without waiting. If the lock is taken, it tries again every 50 milliseconds, for up to 10 seconds. It measures the 10 seconds with a clock that never jumps.
2. If it still does not have the lock, the command ends with the record `{"holder":P,"problem":"store is locked"}`.
3. When the gate has the lock, it empties the lock file and writes its own process number into it: decimal digits with no sign, no leading zero, no white space and no line feed.
4. The gate never deletes the lock file, and it never takes a lock away from another process. The operating system frees the lock when the process that holds it ends, so no lock outlives its holder.

The field `holder`. The gate reads the lock file once, at most 17 bytes. If the file holds 1 to 16 bytes, all of them digits, with no leading zero, and they form a number from 1 to 9007199254740991, `holder` is that number. In every other case `holder` is null. The field shows what the file held at that moment. It can name an earlier holder.

While it holds the lock, the gate may delete what a stopped process left in `tmp/`. It deletes nothing else in the store.

The store must be on a local file system on which these operations work as described.

### 2.5 What the store does not protect against

The rules above protect the store from other users of the machine. Three limits remain.

- Every program that runs as the owner of the store can change it. The gate trusts such programs.
- Records are local and unsigned. The gate detects an object that no longer matches its name. It cannot detect a store that was put back to an earlier state as a whole, or one in which someone rewrote both the objects and the files that name them. The owner is trusted to keep the history of the store.
- The gate does not test the directories above the store. It assumes that the owner controls the directory above the store, so that nobody else can rename or replace the store.

## 3. Commands of stage 1

### 3.1 `version`

```
reliance version
```

The record:

```
{"format":1,"go":GO,"interpreter":I,"revision":R,"version":V}
```

- `version` is the version of the gate. It is a name, as section 4 of the format document defines one.
- `format` is the format number that the gate implements.
- `go` is the version of the Go toolchain that built the gate, as the toolchain reports it.
- `interpreter` is the version of the interpreter for generated code that is built into the gate, or `none`. A gate of stage 1 has none.
- `revision` names the source that the gate was built from. It is 40 lowercase hex digits, or 40 such digits followed by `+dirty` when the source held changes that were not committed, or `unknown` when the build did not record it.

The record describes this build and nothing more. A record or a release that depends on the gate names the exact gate and runtime that made it. Stage 3 defines how. That holds also when `revision` is `unknown` or ends in `+dirty`.

### 3.2 `store init`

```
reliance store init --store DIR --kind KIND
```

`KIND` is `experiment` or `operator`. Any other value is a wrong command line.

The place. After the path is cleaned (section 1.1), the place is usable in two cases:

- nothing is at the path, and the directory above it is there and is a directory;
- the path is a directory that is empty and belongs to the effective user.

In every other case the record is `{"problem":"cannot make a store here"}`: a symbolic link at the path, a file at the path, a directory that is not empty, a directory of another user, nothing above the path, or something above it that is not a directory.

The steps, in this order:

1. If nothing is at the path, the gate makes the directory. Then it sets the access of the directory to the owner only.
2. It makes `tmp`. This entry decides between two commands that start at the same time on one place. The command that finds `tmp` already there ends with `cannot make a store here`. It makes nothing more, and it removes nothing.
3. It makes `objects`, `lines`, `counts` and `cache`, and then the empty file `lock`.
4. It flushes what it made.
5. It writes the canonical text of the store document to a new file in `tmp` and flushes it.
6. It puts that file in its place as `store.json` with an operation that fails when the name exists, and removes it from `tmp`.
7. It flushes the store directory and the directory above it.
8. It writes the record.

Every entry is made with an operation that fails when the entry exists, and with access for the owner only. An entry that exists where one is to be made gives `cannot make a store here`. Any other error of the operating system gives `machine failure`.

A directory has a `store.json` only after step 6, and then the store is complete. If the process is stopped before step 6, the directory is not a store, and the owner removes it. If the process is stopped after step 6, the store is there. After a loss of power before step 7 is done, either of the two can be the case, and `store check` shows which.

The record:

```
{"created":TIME,"kind":KIND}
```

### 3.3 `store check`

```
reliance store check --store DIR
```

After the test of section 2.2, the command walks the store and reports every fault. It takes no lock and changes nothing.

The record when there is no fault, with exit status 0:

```
{"fault_count":0,"faults":[],"objects":COUNT}
```

The record when there is a fault, with exit status 3:

```
{"fault_count":COUNT,"faults":[{"reason":REASON,"where":PATH}, ...],"objects":COUNT,"problem":"store has faults"}
```

What the command looks at:

| Place | Entry | Fault |
| --- | --- | --- |
| The store directory | An entry other than the seven of section 2.1 | `unexpected entry` |
| `lines/` and `counts/` | Any entry | `unexpected entry` |
| `objects/` | A name that is not two lowercase hex digits | `unexpected entry` |
| `objects/` | A name of two lowercase hex digits that is not a directory | `wrong kind of entry` |
| A directory of two digits | A name that is not 62 lowercase hex digits | `unexpected entry` |
| A directory of two digits | A name of 62 lowercase hex digits that is not a regular file | `wrong kind of entry` |
| A directory of two digits | A regular file with a name of 62 lowercase hex digits and more bytes than the size limit | `too large` |
| A directory of two digits | Such a file within the size limit, whose bytes do not have its name as their SHA-256 | `does not match its name` |

- The command looks at every entry without following a symbolic link. A symbolic link is never a directory and never a regular file.
- An entry with the fault `unexpected entry` or `wrong kind of entry` is not looked at further. The command does not go into it.
- A directory of two digits and a regular file with a name of 62 digits have one more test. If such an entry belongs to another user, or the group or others can write to it, it has the fault `open to others`. An object file can have this fault together with `too large` or `does not match its name`. A directory of two digits with this fault is still looked into.
- The bytes of a file that is `too large` are not read.
- The command does not look inside `cache/` and `tmp/`.
- An error of the operating system while the command lists a directory, looks at an entry or reads a file ends the command with `machine failure`. The command never reports a part of the store as if it were the whole.

The fields:

- `objects` is the number of regular files with a name of 62 lowercase hex digits in a directory of two digits, with or without a fault.
- `where` is the path of the entry from the store directory, with `/` between the names. In each name, every byte that is not an ASCII letter, a digit, `.`, `_` or `-` is written as `%` and two lowercase hex digits.
- `faults` is in ascending order of `where`, and for the same `where` in ascending order of `reason`. Both are compared as strings, code point by code point.
- `faults` holds at most the first 1,000 faults in that order. `fault_count` is the number of all faults.

What the record establishes. It reports the entries that the command saw during its walk. Two equal stores give equal records when nothing writes to them during the walk. A write that completes during the walk can be seen or missed. A record without a fault says that the layout is right and that every object the command saw matches its name. It does not say that every object which a release needs is there. Later stages test that with their own commands.

## 4. Worked examples

An implementation must reproduce every value in this section.

### 4.1 Times

| String | Result |
| --- | --- |
| `2026-12-01T14:02:00Z`, `2024-02-29T23:59:59Z`, `0001-01-01T00:00:00Z` and `9999-12-31T23:59:59Z` | A time |
| `2026-02-29T00:00:00Z`, `2026-02-30T00:00:00Z` and `2026-13-01T00:00:00Z` | Not a time |
| `2026-12-01T24:00:00Z`, `2026-12-01T14:60:00Z` and `2026-12-01T14:02:60Z` | Not a time |
| `0000-01-01T00:00:00Z` | Not a time |
| `2026-12-01T14:02:00.5Z`, `2026-12-01 14:02:00Z`, `2026-12-01T14:02:00+00:00` and `2026-12-01T14:02:00z` | Not a time |
| `2026-12-1T14:02:00Z` and `2026-12-01T14:02Z` | Not a time |

### 4.2 The store document

For a store made at `2026-12-01T14:02:00Z`, `store.json` holds these bytes.

Kind `experiment`, 80 bytes, SHA-256 `5131baeeb168f583eeb61c5b8f4ff411ea47538cc97f930b44697ef057712d1e`:

```
{"created":"2026-12-01T14:02:00Z","format":1,"kind":"experiment","type":"store"}
```

Kind `operator`, 78 bytes, SHA-256 `355078c23d3b41a1768ea4daecd804257e8564d50c7518943e3f1746eccbe5b0`:

```
{"created":"2026-12-01T14:02:00Z","format":1,"kind":"operator","type":"store"}
```

Each of these changes to the first file gives `not a store`: a line feed at the end; a space after the first comma; the fields in another order; the kind `other`; `"format":2`; one more field; no field `created`; the time `2026-02-30T00:00:00Z`; the key `kind` written as `k\u0069nd`; an empty file.

### 4.3 Objects

| Bytes | Name | File |
| --- | --- | --- |
| The two bytes `[]` | `4f53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945` | `objects/4f/53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945` |
| No bytes | `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855` | `objects/e3/b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855` |

### 4.4 The field `where`

| Path of the entry | `where` |
| --- | --- |
| `notes.txt` | `notes.txt` |
| `my notes.txt` | `my%20notes.txt` |
| `A_b-c.d` | `A_b-c.d` |
| `100%` | `100%25` |
| A name of the five bytes 63 61 66 C3 A9 | `caf%c3%a9` |
| A name of the three bytes 61 0A 62 | `a%0ab` |
| A name of the three bytes 61 5C 62 | `a%5cb` |
| `objects/4F` | `objects/4F` |
| `objects/4f/abc` | `objects/4f/abc` |

These nine values of `where` are in ascending order: `a`, `a%20b`, `a-b`, `a.b`, `a/b`, `a0`, `aB`, `a_b`, `ab`.

### 4.5 Records

`store init` with the kind `experiment` at `2026-12-01T14:02:00Z`:

```
{"created":"2026-12-01T14:02:00Z","kind":"experiment"}
```

`store check` on a new store:

```
{"fault_count":0,"faults":[],"objects":0}
```

`store check` after the two objects of section 4.3 were written:

```
{"fault_count":0,"faults":[],"objects":2}
```

Then seven things are done to that store by hand:

- one byte of the object `[]` is changed;
- the object with no bytes is made writable by the group;
- a file `my notes.txt` is put into the store directory;
- a file `x` is put into `lines/`;
- a directory `zz` is put into `objects/`;
- a file `abc` is put into `objects/4f/`;
- a regular file `ab` is put into `objects/`.

`store check` then gives this record of 566 bytes with its line feed, with exit status 3. Its SHA-256 with the line feed is `304445c922a36aa4614cf5a31a294a86d9ffb921eeeac4c84114931dd79e17bb`:

```
{"fault_count":7,"faults":[{"reason":"unexpected entry","where":"lines/x"},{"reason":"unexpected entry","where":"my%20notes.txt"},{"reason":"does not match its name","where":"objects/4f/53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945"},{"reason":"unexpected entry","where":"objects/4f/abc"},{"reason":"wrong kind of entry","where":"objects/ab"},{"reason":"open to others","where":"objects/e3/b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},{"reason":"unexpected entry","where":"objects/zz"}],"objects":2,"problem":"store has faults"}
```

In that store, a read of either of the two objects gives `evidence missing`: the first does not match its name, and the second is writable by the group.

An object with two faults is listed twice, in the order of the reasons:

```
{"fault_count":2,"faults":[{"reason":"does not match its name","where":"objects/4f/53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945"},{"reason":"open to others","where":"objects/4f/53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945"}],"objects":1,"problem":"store has faults"}
```

With 1,500 unexpected files in the store directory, named `x0000` to `x1499`, `fault_count` is 1500, and `faults` holds 1,000 entries, from `x0000` to `x0999`.

### 4.6 Problem records

Each record is shown without its line feed. The number of bytes includes the line feed.

| Record | Bytes | Exit status |
| --- | --- | --- |
| `{"problem":"usage"}` | 20 | 2 |
| `{"problem":"cannot make a store here"}` | 39 | 2 |
| `{"problem":"not a store"}` | 26 | 3 |
| `{"problem":"store is not safe"}` | 32 | 3 |
| `{"holder":4242,"problem":"store is locked"}` | 44 | 3 |
| `{"holder":null,"problem":"store is locked"}` | 44 | 3 |
| `{"problem":"evidence missing"}` | 31 | 3 |
| `{"problem":"machine failure"}` | 30 | 4 |
| `{"problem":"gate fault"}` | 25 | 5 |

### 4.7 The version record

A gate of version `0.1.0-dev`, built by the toolchain `go1.26.10` from a build that did not record the revision:

```
{"format":1,"go":"go1.26.10","interpreter":"none","revision":"unknown","version":"0.1.0-dev"}
```

### 4.8 The lock file and the field `holder`

| Content of the lock file | `holder` |
| --- | --- |
| `4242` | 4242 |
| `1` | 1 |
| `9007199254740991` | 9007199254740991 |
| No bytes | null |
| `0` | null |
| `04242` | null |
| `4242` and a line feed | null |
| A space and `4242` | null |
| `4242` and a space | null |
| `+4242` | null |
| `-1` | null |
| `12a` | null |
| `9007199254740992` | null |
| `12345678901234567`, which has 17 digits | null |
| `4242` and a zero byte | null |

### 4.9 Paths

| Path as given | Cleaned path |
| --- | --- |
| `store`, `store/`, `store//` and `./store` | `store` |
| `a//b` and `a/./b` | `a/b` |
| `a/b/..` | `a` |
| `a/b/../c` | `a/c` |
| `link/.` | `link` |
| `/tmp/x/` | `/tmp/x` |
| `/..` and `/` | `/` |
| `/../a` | `/a` |
| `../a` | `../a` |
| `a/../..` | `..` |
| `.` and `./` | `.` |
| `--kind` | `--kind` |
| The empty path | A wrong command line |

So when `link` is a symbolic link to a store, each of `link`, `link/` and `link/.` gives `store is not safe` for `store check`, and `cannot make a store here` for `store init`.

## Changes to earlier stages

None.
