# Gate interface

Stages 1, 2 and 3.

This document describes the gate: its commands, its store, and the documents it writes. It builds on the data format in `format.md`. Values, canonical text, hashes, names and the strict decoder are defined there.

The document is written in stages. Each stage is frozen before the code for it is written. A later stage adds sections. It changes the text of an earlier stage only through a change that is listed at the end of this document.

| Stage | Holds |
| --- | --- |
| 1 | The rules for every command, the store, and the commands `version`, `store init` and `store check` |
| 2 | Sources, the runtime for generated code, and building a scope |
| 3 | Function agreements, artifact tables, checks, releases and calls, and the verification layer: the service, its socket, the console, the adapter and the build commands |
| 4 | Licenses and computed tables: the review protocol of sections 4 and 5 of the paper in `paper/` |
| 5 | Handlers: sessions and serving |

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

## 5. Sources and the dialect

Stage 2 lets the gate run generated code. Such code is written in Starlark, a small language with the look of Python. The gate runs it only in a worker (section 7), and only under a runtime profile (section 6).

### 5.1 Sources

A source is a sequence of bytes that holds a Starlark program. It has at most as many bytes as the source size limit of the profile, and it is valid UTF-8. The gate stores a source unchanged as an object, so its name is the SHA-256 of its bytes.

A source is loaded once in a worker process:

1. The interpreter reads the text under the file name `source`. It refuses a text that is not a program of the dialect.
2. The top level of the program runs, under the step limit.
3. Everything the program defined is frozen. Nothing that a call does can change what a later call sees.
4. The gate tests that every function which the command needs is there (section 5.3).

A source does not load when the parent refused it for its size or its text, or when it fails one of these steps: the reading, the top level, which includes the step limit, or a needed function. The command that submitted it ends with the problem `source does not load` (section 9.1), exit status 2. A source that does not load has no outcomes.

A loading can also end without any report, after its worker was ready: its time limit passed, its worker ended, or the reply could not be used. That is no result (section 5.5): the problem `no result` with `at` null, exit status 4. If the time limit of the command ended first, the problem is `time limit reached` (section 7.4). Neither says anything about the source.

### 5.2 The dialect `reliance-1`

The dialect is fixed by the interpreter that the profile names and by these settings.

- Every optional feature of the interpreter is off. So the text is refused when it uses `while`, the name `set`, an `if` or a `for` at the top level, or a second assignment to a global name.
- The built-in names are the names of the interpreter without `print` and without `set`. There are 31:

  `False None True abs all any bool bytes chr dict dir enumerate fail float getattr hasattr hash int len list max min ord range repr reversed sorted str tuple type zip`

  `print` has no built-in meaning. A source that uses the name without defining it does not load, as for any name that is not defined. A source may define a global with that name.
- `fail` is supplied by the gate in place of the one of the interpreter. A call of it ends the running call with the outcome kind error. Its arguments are dropped. A source may define a global function with the name `fail`. Then that name means the function of the source, in that source, and a call of it is an ordinary call.
- A statement `load` is accepted by the reader and fails when it runs. So a source with a `load` statement does not load.
- A function that calls itself, directly or through other functions, fails at the call. The source still loads when the top level does not make such a call.
- Nothing else is added. A program has no access to files, to the clock, to random numbers or to the network.
- A program may use numbers with a fraction in its own work. Such a number is not a value, so a program cannot return one.
- A string of the dialect is a sequence of bytes. `len` of a string counts bytes.

Steps. The step count of a call is the step counter of the interpreter. In the pinned interpreter the counter rises by 10 when a function of the source is entered, by 10 after every call that a program makes, and by 10 at every turn of a loop or of a comprehension. A call reaches the step limit when the counter is at or above the limit. So the default limit of 1,000,000 allows a little under 100,000 turns of a loop. The count of a call is fixed by the source and the arguments.

The step limit bounds loops. It does not bound one operation: a single call of a built-in function can run long or build a large object without a step. The time limit and the memory limit of the worker stop such a call (section 7.4).

### 5.3 Functions that a command needs

A command names the functions it needs, each with a number of parameters. A function name in a document is a string of 1 to 64 characters. The first is an ASCII letter or `_`. Each other one is an ASCII letter, a digit or `_`.

A needed function is there when the source binds that global name to a function that the source itself defines, with `def` or `lambda`, and the function has exactly the needed number of parameters. It has no `*args` parameter, no `**kwargs` parameter and no keyword-only parameter. A parameter may have a default. A built-in function under a global name does not count.

| Source | Functions |
| --- | --- |
| Scope module (section 9.3) | The filter that the scope source names: `p(x)` |
| Function artifact (stage 3) | `run(x)` gives the result for the input `x` |
| Predicates of a function agreement (stage 3) | The names that the manifest gives. A value clause is `p(x, y)`. An error clause and a case selector are `p(x)` |
| Handler artifact (stage 4) | `start()` gives the initial state. `step(state, event)` gives the next state and the output |

Here `x` is an input and `y` an outcome value. Stage 4 adds the functions of a handler agreement and of a scope monitor.

### 5.4 Values into a program and out of it

Into a program. null becomes `None`. true and false become `True` and `False`. A whole number becomes an int. A string becomes a string with the same UTF-8 bytes. A list becomes a list. A record becomes a dict whose keys were put in in ascending order of the keys. Every argument is frozen before the call, so a program cannot change it.

Out of a program. The gate turns a result into a value by one walk over the result. The walk keeps a running size, which starts at 0, and it knows how many lists and records are around the part it looks at. The parts are visited in this order: the items of a list or tuple in their order, and the entries of a dict in the order in which the program put them in, the key before its value.

| Part | What the walk does |
| --- | --- |
| `None` | Adds 4 to the size. The value is null |
| `True`, `False` | Adds 4 or 5. The value is true or false |
| An int | If it is outside the range of whole numbers of the format document, the result is not a value. Otherwise the walk adds the number of characters of its decimal form |
| A string | If it has more bytes than the value size limit, the result is too large. Otherwise, if it is not valid UTF-8, the result is not a value. Otherwise the walk adds the size of its canonical text |
| A list or a tuple | If more than 31 lists and records are around it, the result is too large. Otherwise the walk adds 2 for the two brackets. Then it takes the items in order. For each item it first adds 1 for the comma, unless the item is the first, and then visits the item. The value is a list |
| A dict | The same test, and 2 for the two braces. Then it takes the entries in the order in which the program put them in. For each entry it first adds 1 for the comma, unless the entry is the first. The key must be a string, else the result is not a value. The key is tested and counted as a string. Then the walk adds 1 for the colon and visits the value of the entry. The value is a record. Its fields are put in ascending order only when its canonical text is written |
| Anything else | The result is not a value. Examples: every number of the float type, also 2.0, a function, a range, bytes |

After each addition, a size above the value size limit means the result is too large. A size equal to the limit is not too large. The walk stops at the first part that decides. So a result can be too large although a later part is not a value, and the other way round. Section 10.3 shows the order with a limit of 2 bytes.

A value that the walk gives has a canonical text of at most the value size limit, and its depth is at most 32. A list that holds itself is too large, because the walk meets the depth rule. The walk takes one part at a time. Before it stops, its work and its memory depend on the value size limit and not on the length of a list or dict of the program.

The depth of 32 is fixed. It leaves room for every document of the gate that holds a value under the default depth limit of 64.

### 5.5 From a call to an outcome

A call runs one function of a loaded source on arguments.

| What happened | Outcome |
| --- | --- |
| The function returned, and the result is a value by the walk of section 5.4 | Kind value, with that value |
| The program called the `fail` of the gate | Kind error |
| The program stopped on any other error. Or the result is not a value | Kind fault |
| The call reached the step limit. Or the result is too large | Kind limit |

These four are fixed by the source, the function, the arguments and the profile. Every run that ends with an outcome gives the same outcome. A run can also end without one, on any machine and at any time:

No result. The worker ended, a time limit passed, or the reply of the worker could not be used (section 7.5). This is not an outcome. It depends on the machine. It never appears in a table and never counts as a pass.

A call that gives a pair. `step(state, event)` of a handler must return a list or a tuple of exactly two items, the next state and the output. Any other result is a fault. The two items are turned into values one after the other, the state first, each by its own walk with its own size count. The first item that is not a value makes the outcome a fault, and the first item that is too large makes it a limit. The value size limit applies to each item alone. The pair has no limit of its own.

A predicate. A function that must decide (a filter, a clause, a case selector) decides when its outcome is of kind value and the value is true or false. In every other case it could not decide: another value such as 1 or null, an error, a fault or a limit.

A value that a build needs. Where a build cannot go on without a value from a call (the initial state of a handler, the next state of a monitor), any outcome other than kind value fails the build.

## 6. The runtime profile

The runtime profile is the fixed setting under which the gate runs generated code.

```
{"format":1,"type":"runtime-profile","dialect":"reliance-1",
 "interpreter":{"module":TEXT,"version":TEXT,"sum":TEXT},
 "go":TEXT,"platform":TEXT,"worker_policy":TEXT,
 "limits":{"steps":N,"call_ms":N,"worker_bytes":N,"value_bytes":N,"source_bytes":N},
 "totals":{"build_ms":N,"tabulate_ms":N,"workers":N}}
```

| Field | Meaning | Allowed | Default |
| --- | --- | --- | --- |
| `dialect` | The dialect of section 5.2 | `reliance-1` | |
| `interpreter` | The module of the interpreter, its version and its checksum, as the Go module system records them | The one built into the gate | |
| `go` | The version of the Go toolchain that built the gate, as the toolchain reports it | The one of the gate | |
| `platform` | The operating system and the processor family, such as `linux/amd64` | The one of the gate | |
| `worker_policy` | The name of the worker policy (section 7.2) | The one of the gate | |
| `limits.steps` | The step limit of one call | 1 to 9007199254740991 | 1000000 |
| `limits.call_ms` | The time limit of one call, in milliseconds | 1 to 3600000 | 3000 |
| `limits.worker_bytes` | The address space that a worker may add after its start, in bytes | 1 to 68719476736 | 536870912 |
| `limits.value_bytes` | The value size limit | 65536 only | 65536 |
| `limits.source_bytes` | The source size limit | 1 to 1048576 | 65536 |
| `totals.build_ms` | The time limit of the work of one build, in milliseconds | 1 to 86400000 | 600000 |
| `totals.tabulate_ms` | The time limit of one tabulation of an artifact, in milliseconds. Stage 3 uses it | 1 to 86400000 | 600000 |
| `totals.workers` | The largest number of worker processes of one command at one time | 1 to 64 | 2 |

Every number is a whole number. The value size limit is the default of the format document in this revision, so that every document the gate writes can be read under the default limits.

The default profile of a gate has the five fields that describe the gate and the defaults above. A command that runs code uses the default profile, or the profile in the file that `--profile` names.

A profile from a file is tested in two steps. First it must be a document of this shape with every number in its range. If not, the problem is `document is not valid` with the option `--profile`. Then its `dialect`, `interpreter`, `go`, `platform` and `worker_policy` must equal those of the gate. If not, the problem is `profile does not fit this gate`. A gate never runs code under a profile that describes another gate.

A profile is stored as an object: its canonical text. Every build record names its profile by hash. A result that was made under one profile says nothing under another.

## 7. Workers

### 7.1 What a worker is

The gate runs generated code only in worker processes. A worker is the program of the gate itself, started again by the gate. The gate process that starts it is the parent.

- The parent starts the worker from `/proc/self/exe`, so the worker runs the same program file as the parent. The arguments that select the worker mode are not a command of this document. A person has no use for them.
- The arguments of the start give the worker its role and the numbers it needs before it can read anything: the step limit, the value size limit and `worker_bytes`. The parent has tested them as part of the profile. They hold no source and no value of a task.
- The worker gets an empty environment and three pipes to the parent as its standard streams. It gets nothing else.
- A worker process has one role and loads exactly one source, once. It then answers calls of that source. It never loads a second source.
- The roles are: the module of a scope, an artifact, and the predicates of an agreement. Stage 4 adds roles. An artifact and the predicates that judge it never run in one process, also when the two sources have the same bytes or one source defines the functions of both. A parent that uses a worker again uses it only for the same role and the same source.
- The worker computes. The parent decides. The parent never reads Starlark.

There is no way to run a source without the restriction of section 7.2. This stage defines no diagnostic mode.

### 7.2 The worker policy `linux-amd64-1`

A worker does all of this, in this order, before it reads anything from the parent.

1. It closes every file descriptor other than its three standard streams.
2. It sets its limits: the address space to its size at that moment plus `worker_bytes`, the size of a core file to 0, the size of a file it writes to 0, the number of open files to 16, locked memory to 0, and message queues to 0.
3. It makes itself not dumpable, and it gives up the right to gain new rights (`no_new_privs`), on every thread.
4. Landlock. The kernel must offer Landlock version 6 or later. The worker makes a rule set that handles every right of versions 1 to 11 that the kernel's version has: all file rights, all network rights, and the two scopes (signals, and unix sockets by abstract name). The rule set allows nothing. The worker applies it to every thread.
5. It tests Landlock, with the checks of the table below.
6. The system call filter. The worker installs a filter (seccomp) for all threads in one call. On a processor family other than amd64 the filter ends the process. A call on the list below goes through. Every other call fails with the error `EPERM`.
7. It tests the filter, with the checks of the table below.
8. It tells the parent that it is ready.

If any step fails, the worker writes a line for people and ends. It never tells the parent that it is ready, and it reads no source.

Every thread. Steps 3 and 4 use the operation of the Go runtime that makes one system call on every thread of the process while no other code of the process runs (`syscall.AllThreadsSyscall`). That operation ends the process when the threads do not all give the same result, so a restriction is on every thread or the worker is gone. It needs a program built without cgo, which the gate is. A thread that starts later takes the restrictions of the thread that starts it. The kernel does that for `no_new_privs`, for Landlock and for the filter. The filter of step 6 is installed with the kernel's own flag for all threads, which fails as a whole when one thread cannot take it. The checks on two threads from before, and on a new thread, are samples that show the mechanism at work. The rule is for every thread.

Landlock versions. Version 6 is the first with the two scopes. On a kernel with a version above 11, the worker handles the rights of version 11 and no more. The policy relies on no right that it does not name. The filter refuses every call that is not on its list, and every call on the list with arguments that the list does not allow. The policy assumes that a later kernel keeps the behavior of the calls on the list.

The system calls that go through:

- with any arguments: `read`, `write`, `close`, `munmap`, `madvise`, `futex`, `exit`, `exit_group`, `rt_sigaction`, `rt_sigprocmask`, `rt_sigreturn`, `sigaltstack`, `getpid`, `gettid`, `nanosleep`, `clock_gettime`, `sched_yield`, `epoll_create1`, `epoll_ctl`, `epoll_pwait`, `eventfd2`, `restart_syscall`;
- `clone`, only with exactly the flags that the Go runtime uses for a new thread, 0xd0f00;
- `mmap` and `mprotect`, only without the right to execute the memory;
- `tgkill`, only to a thread of the worker itself.

The checks:

| After | Check | Must give |
| --- | --- | --- |
| Landlock | Open the directory `/` for reading | `EACCES` |
| Landlock | Open `/dev/null` for writing | `EACCES` |
| Landlock | Connect a TCP socket to 127.0.0.1, port 1 | `EACCES` |
| Landlock | Send signal 0 to the parent | `EPERM` |
| Landlock | Two threads that were started before step 4 each open the directory `/` | `EACCES`, both |
| The filter | Open the directory `/`, with and without `O_PATH` | `EPERM`, both |
| The filter | Create a TCP socket, and a unix socket | `EPERM`, both |
| The filter | Send signal 0 to the parent, with `kill` and with `tgkill` | `EPERM`, both |
| The filter | Map one page of memory with the right to execute | `EPERM` |
| The filter | `clone` with the flags of a new process | `EPERM` |
| The filter | The two threads from before each open the directory `/` | `EPERM`, both |
| The filter | Start a new thread and get a result from it | It works |

A check that gives anything else fails the step. No check makes a file or a directory, so a check that goes through where it must fail leaves nothing on the machine: the worker closes what it opened, and a process that `clone` made ends at once.

Landlock is tested before the filter is there, because afterwards the filter answers first.

Why two layers. On this machine Landlock alone still let a process read the size and the times of a file of the user, change the mode and the times of such a file, create TCP, UDP, netlink and unix sockets, and map memory with the right to execute. With the filter, each of 20 probes was refused, on a new thread and on threads that were there before. Evidence in the planning folder: `spike-worker2/results.txt`, run of 2026-11-27 01:49 UTC, and `spike-worker2/landlock-open-probe.txt` for the check on `/dev/null`, run of 2026-11-27 03:30 UTC. Both on kernel 7.3.3 with Landlock version 11.

What the policy depends on. The list of system calls and the flags of `clone` belong to the Go runtime of one Go version. The profile names the Go version for this reason. A gate that was built by another Go version can need another call. Then the call fails with `EPERM`, and what the runtime does next is not fixed by this document. The saved runs cover the machine, the kernel and the Go version that they name. A worker that passes its checks at the start has shown those checks and nothing more about a runtime that was not tested. A gate built by another Go version needs the tests of its worker run again before its results count. A different list is a different policy with a new name, and it needs a change to this document.

These rules and the saved runs are evidence for the policy. That the worker of a built gate is restricted is shown on that gate: by its own checks at every start, and by the tests of the package `internal/worker`.

### 7.3 Start and end of a worker

- The parent waits up to 10 seconds for the worker to say that it is ready. A worker that is not ready in time is stopped.
- The first workers. A command that needs workers starts its first workers, and each of them must be ready, before the parent sends a source to any worker. If one of them cannot be started, ends before it is ready, or is not ready in time, the command ends with the problem `workers unavailable`. No generated code has run.
- Later workers. A worker that is started later, in place of one that was stopped, and that does not become ready gives no result for the load or the call that waited for it.
- A worker ends when its standard input ends. It watches its standard input all the time, also in the middle of a call, and ends at once. So when the parent ends for any reason, its workers end too.
- When a command ends, it has stopped every worker it started and has waited for each of them.
- The parent reads the standard error of a worker all the time, keeps at most the first 65,536 bytes for each worker, and drops the rest. It shows what it kept on its own standard error, with every byte that is not printable ASCII as an escape. Nothing depends on this text.
- A command starts at most `totals.workers` worker processes at one time. `reliance service` is one command: across all its requests it has at most `totals.workers` workers at one time (section 22.1).

### 7.4 The limits of a call

| Limit | Who enforces it | When it is reached |
| --- | --- | --- |
| `steps` | The worker, through the interpreter. The loading and every call start with a new count | The outcome is of kind limit |
| `value_bytes` and the depth of 32 | The worker, in the walk of section 5.4. The parent tests the reply again | The outcome is of kind limit |
| `call_ms` | The parent, with a clock that never jumps. The time starts before the parent begins to send the request. The complete reply must be there before the time ends | The parent stops the worker. No result |
| `worker_bytes` | The kernel | The worker ends. No result |

The loading of a source counts as one call for the step limit and the time limit. A source whose top level reaches the step limit does not load. A source whose loading passes the time limit, or ends the worker, gives no result.

A command also has a time limit for all its work with workers, such as `totals.build_ms`. It starts when the first worker is started. It covers the starting of workers, the loading, the sending and the waiting. It is over when the result of that work is decided: from then on, the time that passes while the parent stops its workers and waits for them changes nothing. Before that, whichever limit ends first applies, also while the parent waits to send a request. A complete reply counts when it was received before its limit ended. When both limits end at the same moment, the limit of the command counts.

### 7.5 Requests and replies

The bytes that the parent and a worker exchange are not part of this document. Both ends are the same program. These rules hold for them.

- Every request has a number. A reply repeats the number of its request. The parent does not send a second request to a worker before the reply to the first is complete.
- A reply has exactly the shape that its request allows, and nothing more. For a call it is an outcome. For a call that gives a pair it is two values, or one kind that is not value. For a load it is success or the fields of section 9.1.
- A value is sent as its canonical text. The parent decodes that text with the strict decoder and takes it only when it is the canonical text of the decoded value, has at most as many bytes as the value size limit, and is at most 32 deep. The parent keeps those bytes. The same bytes are checked, hashed, stored and given to the caller. The parent never writes a value again from a decoded form.
- The kinds error, fault and limit carry nothing else.
- The largest size of a reply is twice the value size limit and 4,096 bytes more: 135,168 bytes under the profile of this revision. The parent knows from the reply itself where it ends, and it never reads more than the largest size and one byte. So it can tell a complete reply of exactly the largest size from a longer one.
- A reply cannot be used when it is longer than that, is cut short, has a field too many or a field twice, has the wrong number, has a shape that its request does not allow, or holds a value that fails the test above. The parent stops that worker, and the call has no result.
- A reply that says the program reached a limit is an outcome. A reply that cannot be used is not. The two never mix.
- A hash is always computed by the parent. A hash from a worker is never used.

## 8. Build records

A build makes a document by the gate's own work from inputs that came from outside. Stage 2 has one kind of build, the build of a scope. The same scope document can come from two different sources, so the scope alone does not say how it was made. A build record says it.

```
{"format":1,"type":"build","made":"scope","result":H,"source":H,"module":M,"profile":H,"gate":{"version":V,"revision":R}}
```

- `made` says what was built. In stage 2 it is `scope`.
- `result` is the hash of the document that was built.
- `source` is the hash of the document that described it: for a scope, the scope source.
- `module` is the name of the object that holds the source with the functions, or null when no function was needed.
- `profile` is the hash of the runtime profile that was in force. It is there also when no code ran.
- `gate` holds `version` and `revision` as the command `version` gives them.

A build record has no time in it. Two builds that succeed, by the same gate with the same inputs and the same profile, write the same build record. A build can also fail on the machine, as section 9.3 says.

What a build record establishes: this gate, under this profile, made `result` from `source` and `module`. It names the gate as far as the gate knows its own source. It is not proof of the exact program. Stage 3 defines the exact identity of a gate for the records that a release depends on.

A scope document means what its bits say, whoever built it. The build record is the history of the scope, not its meaning.

## 9. Commands of stage 2

### 9.1 Problems of stage 2

| `problem` | Exit status | When | Other fields of the record |
| --- | --- | --- | --- |
| `input file cannot be used` | 2 | An input file is not there, is not a regular file, may not be read, or has more bytes than its limit (section 9.2) | `option` |
| `document is not valid` | 2 | An input file does not hold a document of the needed type, or the document breaks one of its rules | `option` |
| `profile does not fit this gate` | 2 | Section 6 | None |
| `module mismatch` | 2 | The scope source names a function and no module was given, or a module was given and the scope source names no function | None |
| `source does not load` | 2 | Section 5.1 | `option`, `step`, `line`, `column`, `message` |
| `scope cannot be built` | 2 | Section 9.3 | `reason`, `at` |
| `unknown object` | 2 | A hash on the command line names no object in the store | `option` |
| `wrong kind of object` | 2 | The object that a hash on the command line names is not a document of the kind that the option needs | `option` |
| `out of range` | 2 | `--from` is larger than the number of items (section 9.4) | None |
| `workers unavailable` | 4 | Section 7.3 | None |
| `no result` | 4 | A call that the build needed had no result (section 5.5) | `at` |
| `time limit reached` | 4 | The work of the build took longer than `totals.build_ms` | None |

`option` is the name of the option whose value is meant, such as `--module`.

The fields of `source does not load`:

| `step` | When | `line` and `column` | `message` |
| --- | --- | --- | --- |
| `size` | The file has more bytes than the source size limit | null | `the source has more bytes than the limit` |
| `text` | The bytes are not valid UTF-8 | null | `the source is not valid UTF-8` |
| `parse` | The interpreter refused the text before it ran any of it: a syntax error, a name that is not defined, or a form that the dialect does not have | The place of the first error that the interpreter reports | The message of that error |
| `run` | The top level stopped: an error, a call of `fail`, the step limit, or a `load` statement | The place in the source where the program stopped: the innermost one, when functions of the source called each other | For a call of `fail`: `fail was called`. For the step limit: `the step limit was reached`. Otherwise the message of the interpreter |
| `functions` | A needed function is missing, is not a function of the source, or does not have the needed parameters | null | `the function NAME is missing`, or `NAME is not a function of the source`, or `the function NAME does not take exactly N parameters` |

`line` and `column` count from 1, and a column counts characters (Unicode code points). Both are null when the interpreter gives no place. The message of the interpreter is the message of the error alone, without a file name, a place or a call stack in front of it. In `message`, every byte that is not printable ASCII, and the backslash, is written as `\x` and two lowercase hex digits. Then the first 256 bytes of that text are kept, also when the cut falls inside such an escape. The record holds the result as an ordinary string. The steps `size` and `text` are tested by the parent. The other three come from the worker. When several needed functions fail, the first one in the order in which the command names them is reported.

The text of `message` comes from the interpreter and can hold text from the source. It is data. No decision of the gate depends on it. The escapes make it safe to print. They do not make it free to pass on: a caller that sends it to another party applies its own rules for what may leave the machine.

When several problems hold, the command reports the first one that its steps meet, as in stage 1.

### 9.2 Input files

An option that takes a file takes one path. An empty path is a wrong command line. The gate opens the path as the operating system resolves it. It does not wait on an entry that is not a regular file. It reads at most the limit and one byte more, and it uses exactly the bytes it read.

| What the gate finds | Result |
| --- | --- |
| Nothing at the path, a part of the path that is not a directory, a loop of symbolic links, or a name that is too long (`ENOENT`, `ENOTDIR`, `ELOOP`, `ENAMETOOLONG`) | `input file cannot be used` |
| The process may not open the file (`EACCES`) | `input file cannot be used` |
| The entry is not a regular file | `input file cannot be used` |
| The file has more bytes than the limit | `input file cannot be used`. For a source it is `source does not load` with the step `size` |
| Any other error of the operating system | `machine failure` |

| File | Limit | Read as |
| --- | --- | --- |
| A document (`--source`) | The default limits of the strict decoder: 67,108,864 bytes, depth 64, 8,000,000 values | The strict decoder, then the rules of the document. The file may hold white space, and its fields may be in any order |
| A profile (`--profile`) | 4,096 bytes | The same |
| A source (`--module`) | The source size limit of the profile | Bytes |

A document that the gate stores is stored as its canonical text. So the name of the object is the hash of the document. When the gate reads a document from the store, the object must be the canonical text of a document of the needed type. An object that decodes to such a document but holds other bytes is not accepted as that document.

A hash on the command line is 64 lowercase hex digits. Anything else is a wrong command line. The object is read by the steps of section 2.3, and the first row that holds decides:

| What the gate finds | Result |
| --- | --- |
| No directory of two digits for the name, or no entry for the object in it | `unknown object`, with the option. Exit status 2 |
| The directory or the entry is of the wrong kind, fails the test of owner and mode, changed while it was opened, is too large, or its bytes do not match the name | `evidence missing`. Exit status 3 |
| Any other error of the operating system | `machine failure`. Exit status 4 |
| The bytes are not the canonical text of a document, or the document is not of the kind that the option needs | `wrong kind of object`, with the option. Exit status 2 |

An object that another object names, and that is absent, stays `evidence missing`.

### 9.3 `scope build`

```
reliance scope build --store DIR --source FILE [--module FILE] [--profile FILE]
```

The scope source is a document:

```
{"format":1,"type":"scope-source","kind":"function","inputs":D,"where":W,"outcomes":D}
```

- `inputs` and `outcomes` are scope descriptions (section 5 of the format document).
- `where` is null, or the name of a filter function (section 5.3). The filter is `p(x)`, and it is a predicate (section 5.5).
- Stage 2 knows the kind `function` only. Stage 4 adds the kind `handler`.

The steps, in this order. The first failure ends the command. A failure before step 10 writes nothing to the store.

1. The command line, then the test of section 2.2.
2. The profile: the default, or the file of `--profile` (section 6).
3. The scope source is read and tested.
4. `--module` must be given exactly when `where` is not null. Otherwise the problem is `module mismatch`. The module is read. A module with more bytes than the source size limit, or one that is not valid UTF-8, does not load.
5. The size rules, each with its reason for `scope cannot be built`:
   1. The count of `inputs` is at most 100,000. Otherwise `too many cases`.
   2. The largest size of a value that `inputs` or `outcomes` holds is at most the value size limit. Otherwise `value too large`.
   3. The largest depth of a value that `inputs` or `outcomes` holds is at most 32. Otherwise `value too deep`. Only values that a description holds count. A list description with `max_len` 0 holds the empty list alone, of depth 1, whatever its item description is.
6. With a filter: the module is loaded, and the filter is called on every base input in listing order. true keeps the input.
   - If the filter cannot decide for an input, the reason is `filter could not decide`.
   - If a call has no result, the problem is `no result`.
   - When several inputs fail, the first one in listing order decides the record, whatever its kind. A failure is decided when the failed input with the lowest number and the success of every input before it are known. Success is decided when every base input has succeeded. So for the same results the record does not depend on the order in which workers answered. The speed of the machine and the number of workers can still decide which results arrive in time.
   - If no input is kept, the reason is `filter keeps nothing`.
   - If every input is kept, the scope has no filter: `filter` is null.
7. `N * M` is at most 5,000,000, where `N` is the number of cases and `M` the count of `outcomes`. Otherwise the reason is `too many pairs`.
8. The gate builds the scope document (section 7.1 of the format document) and the build record (section 8).
9. Each document that the gate will store must fit the default limits of the strict decoder as its canonical text: at most 67,108,864 bytes, a depth of at most 64, and at most 8,000,000 values. A document at a limit fits. Otherwise the reason is `document too large`. A scope with a filter over `B` base inputs is larger than its scope source, by `B` bytes less the difference of the two shapes, so a source that fits can give a scope that does not.
10. Under the lock (section 2.4) it writes these objects, each flushed, in this order: the scope source, the module if there is one, the profile, the scope document, and last the build record. An object that is there already is read and tested as section 2.3 says, and it is used only when it passes. No file is replaced.
11. It writes the record.

What a failure in step 10 or 11 leaves. The gate does not take back what it wrote. After a failure of the store, complete objects of this build can stay in the store, each under the name of its bytes. The build record is written last, so a build record in the store means that everything it names was written before it. A failure can still come after it: a flush that fails late, or a record that cannot be written to standard output. Then the command ends with exit status 4, as stage 1 says, and the objects can all be there. A caller treats a build as done only with the record and exit status 0. It may run the command again.

The reasons of `scope cannot be built` are `too many cases`, `value too large`, `value too deep`, `filter could not decide`, `filter keeps nothing`, `too many pairs` and `document too large`. In its record, `at` is the number of the base input at which the filter could not decide, and null for every other reason. In the record of `no result`, `at` is the number of the base input whose call had no result, or null when the loading of the module had no result.

The limits of 100,000 cases and 5,000,000 pairs are the defaults of the format document. This command has no option to change them.

The time of the work is measured as section 7.4 says, from the start of the first worker, with a clock that never jumps. When it passes `totals.build_ms` before step 6 has ended with success or with a failed input that decides, the gate ends with `time limit reached`. A result that was decided before the time passed stands. In every case the gate stops all its workers and waits for them before it ends. A scope source without a filter starts no worker and has no such time.

The gate holds no lock while workers run. It takes the lock for step 10 only.

The record:

```
{"base":B,"build":H,"cases":N,"filtered":BOOL,"outcomes":M,"scope":H}
```

- `scope` is the hash of the scope document, and `build` the hash of the build record.
- `base` is the number of base inputs, `cases` the number of cases, and `outcomes` the count of the outcome scope.
- `filtered` is true when the scope document has a filter.

When the command succeeds again with the same inputs and the same profile, it gives the same record, and the hashes are the same.

### 9.4 `scope list`

```
reliance scope list --store DIR --scope HASH --part PART [--from I] [--count C]
```

The command lists values of a scope with their numbers. It takes no lock and changes nothing.

- `PART` is `cases`, `base` or `outcomes`. Any other word is a wrong command line.
- `--from` is a whole number from 0 to 9007199254740991, in decimal digits with no sign and no leading zero. The default is 0. Anything else is a wrong command line.
- `--count` is a whole number from 1 to 1,000 in the same form. The default is 100.
- The object must be a scope document of kind `function` by the rules of the format document, under its default limits. Otherwise the problem is `wrong kind of object`. The depth of 32 is not tested here: it is a rule for building a scope and for running code.

| Part | The list holds | An item |
| --- | --- | --- |
| `cases` | The kept inputs, in case order | `{"base":B,"case":K,"value":V}` |
| `base` | Every base input, in listing order | The same shape. `case` is null for an input that the filter dropped |
| `outcomes` | The values of the outcome scope, in listing order | `{"index":J,"value":V}` |

`base` is the position of the input among the base inputs, from 0. `case` is its case number, from 0. In a scope without a filter the two are equal. A table of an agreement and an artifact table use case numbers.

The record:

```
{"from":I,"items":[...],"next":J,"part":PART,"scope":HASH,"total":T}
```

- `total` is the number of items of the whole list.
- `items` is the longest run of items that starts at position `from`, has at most `--count` items, and whose values have canonical texts of at most 1,048,576 bytes together. A sum equal to that number fits. Only the values count, not the fields around them. One exception: when the first item alone is over that number, `items` holds that one item.
- `next` is the position after the last item given. It is null only when the list ends there.
- `from` equal to `total` gives no items and `next` null. `from` above `total` is the problem `out of range`.

### 9.5 `profile default`

```
reliance profile default
```

The command takes no option and reads no store. The record:

```
{"hash":H,"profile":P}
```

`P` is the default profile of this gate, and `H` is its hash. A caller that wants other limits writes `P` with its changes to a file and gives it with `--profile`.

### 9.6 `version` in a gate of stage 2

The field `interpreter` of the version record is the `version` of the interpreter as the profile gives it.

## 10. Worked examples of stage 2

An implementation must reproduce every value in this section. The values come from two saved runs: one of the gate for documents, records, hashes and pages, and one of the Starlark interpreter for everything the interpreter does. The rule `document too large` of section 9.3 has no example here, because the smallest one needs a source of about 67,000,000 bytes.

### 10.1 The default profile

For a gate built by `go1.26.10-X:nodwarf5` for `linux/amd64`, the default profile is this canonical text of 461 bytes. Its hash is `c0a1bd23547c44becf319cc3656e484ef5f569630450feb992c2931fbbe5abcc`.

```
{"dialect":"reliance-1","format":1,"go":"go1.26.10-X:nodwarf5","interpreter":{"module":"go.starlark.net","sum":"h1:wmJ4xTYwnBup3nwA+3OtmpaCwd90YXVyyCHZQoiD0+0=","version":"v0.0.0-20261021141710-4f4267fb140d"},"limits":{"call_ms":3000,"source_bytes":65536,"steps":1000000,"value_bytes":65536,"worker_bytes":536870912},"platform":"linux/amd64","totals":{"build_ms":600000,"tabulate_ms":600000,"workers":2},"type":"runtime-profile","worker_policy":"linux-amd64-1"}
```

The record of `profile default` has 548 bytes with its line feed, and the SHA-256 of those bytes is `39ad5d0eab5bd32c34f34ec957fac51275ad702d7835d46f9585a47bfcbf403b`.

Profiles from a file, each the default with one change:

| Change | Result |
| --- | --- |
| `steps` 1, `steps` 9007199254740991, `call_ms` 3600000, `worker_bytes` 1, `worker_bytes` 68719476736, `source_bytes` 1048576, `workers` 64 | Accepted |
| `steps` 0, `steps` as the string `5`, `call_ms` 3600001, `worker_bytes` 68719476737, `value_bytes` 65535, `value_bytes` 65537, `source_bytes` 1048577, `build_ms` 86400001, `tabulate_ms` 0, `workers` 65, `workers` true | `document is not valid` |
| One more field in `limits`. No field `workers` | `document is not valid` |
| `go` as `go1.26.11`, `platform` as `linux/arm64`, `worker_policy` as `linux-amd64-2`, `dialect` as `reliance-2`, another `sum` of the interpreter | `profile does not fit this gate` |
| `steps` 0 together with `go` as `go1.26.11` | `document is not valid` |

### 10.2 Sources that do not load

Each source is submitted where the function `run` with one parameter is needed. A line break in a source is shown as `\n`.

| Source | `step` | `line`, `column` | `message` |
| --- | --- | --- | --- |
| `def run(x:\n    return x\n` | `parse` | 1, 11 | `got ':', want ')'` |
| `def run(x):\n    print(x)\n    return x\n` | `parse` | 2, 5 | `undefined: print` |
| `def run(x):\n    return y\n` | `parse` | 2, 12 | `undefined: y` |
| `def run(x):\n    while x:\n        x = 0\n    return x\n` | `parse` | 2, 5 | `this Starlark dialect does not support while loops` |
| `def run(x):\n    return len(set(x))\n` | `parse` | 2, 16 | `this Starlark dialect does not support sets` |
| `if True:\n    a = 1\ndef run(x):\n    return x\n` | `parse` | 1, 1 | `if statement not within a function` |
| `for i in range(3):\n    pass\ndef run(x):\n    return x\n` | `parse` | 1, 1 | `for loop not within a function` |
| `a = 1\na = 2\ndef run(x):\n    return x\n` | `parse` | 2, 1 | `cannot reassign global a declared at source:1:1` |
| `def run(x):\n    return é\n`, with the letter as the two bytes C3 A9 | `parse` | 2, 12 | `undefined: \xc3\xa9` |
| `load('other', 'f')\ndef run(x):\n    return x\n` | `run` | 1, 1 | `load not implemented by this application` |
| `a = [1, 2][5]\ndef run(x):\n    return x\n` | `run` | 1, 11 | `list index 5 out of range [-2:1]` |
| `def g(n):\n    return 1 // n\nb = g(0)\ndef run(x):\n    return x\n` | `run` | 2, 14 | `floored division by zero` |
| `fail('no', 1)\ndef run(x):\n    return x\n` | `run` | 1, 5 | `fail was called` |
| `def g():\n    fail('no')\ng()\ndef run(x):\n    return x\n` | `run` | 2, 9 | `fail was called` |
| `a = [i for i in range(10000000)]\ndef run(x):\n    return x\n` | `run` | 1, 6 | `the step limit was reached` |
| `def g(n):\n    return g(n - 1) if n else 0\nb = g(3)\ndef run(x):\n    return x\n` | `run` | 2, 24 | `function g called recursively` |
| `def other(x):\n    return x\n` | `functions` | null | `the function run is missing` |
| `run = 1\n` and `run = len\n` | `functions` | null | `run is not a function of the source` |
| `def run(x, y):`, `def run():`, `def run(*args):`, `def run(x, **kw):` and `def run(x, *, y = 1):`, each with a body | `functions` | null | `the function run does not take exactly 1 parameters` |
| A source that holds the byte FF | `text` | null | `the source is not valid UTF-8` |
| A source of 65,561 bytes under the default profile | `size` | null | `the source has more bytes than the limit` |

A source of exactly 65,536 bytes loads.

These sources load: `def run(x = 1):` with a body, `run = lambda x: x`, a function that calls itself and is not called at the top level, `a = 1.5 + 2` at the top level, a source that defines its own function `fail`, a source with the global `print = 1`, a comprehension at the top level, and a function defined inside a function.

The record for the second row, for a module:

```
{"column":5,"line":2,"message":"undefined: print","option":"--module","problem":"source does not load","step":"parse"}
```

### 10.3 From a call to an outcome

Each row is the body of `run(x)` under the default profile, with the input given where it matters.

| Body | Outcome |
| --- | --- |
| `return x`, input `["B","A"]` | value `["B","A"]` |
| `return None`, and a body of `pass` | value null |
| `return (1 << 53) - 1` | value 9007199254740991 |
| `return 1 << 53`, and `return -(1 << 53)` | fault |
| `return 1.5`, and `return 2.0` | fault |
| `return 7 // 2` | value 3 |
| `return (1, 2)` | value `[1,2]` |
| `return ()` | value `[]` |
| A dict with `b` put in first and then `a` | value `{"a":2,"b":1}` |
| `return {1: 2}`, and `return {(1, 2): 3}` | fault |
| `return len`, `return range(3)`, and `return b'ab'` | fault |
| `return x[0:1]`, input a string of the one character é | fault. The result is the one byte C3, which is not valid UTF-8 |
| `return len(x)`, the same input | value 2 |
| A list that holds itself | limit |
| An empty list inside 31 more lists | a value of depth 32 and 64 bytes |
| An empty list inside 32 more lists | limit |
| `return 'a' * 65534` | a value of 65,536 bytes |
| `return 'a' * 65535` | limit |
| `return [0] * 32767` | a value of 65,535 bytes |
| `return [0] * 32768` | limit |
| `return [1.5, 'a' * 70000]` | fault |
| `return ['a' * 70000, 1.5]` | limit |
| `fail('no')`, `fail()`, and `return sorted([2, 1], key = lambda v: fail('no'))` | error |
| `return x[5]`, input `["A"]` | fault |
| `return 1 // x`, input 0 | fault |
| `x.append('C')`, input `["A"]` | fault. The input is frozen |
| A call of a function that calls itself | fault |
| A loop of 100,000 turns | limit |
| `return [k for k in x]`, input the record with the keys `b` and `a` | value `["a","b"]` |
| `return [type(v) for v in x]`, input `[null,true,1,"s",[],{}]` | value `["NoneType","bool","int","string","list","dict"]` |
| `return hash('abc')` | value 96354 |

The order of the walk. Each row is the body of `run(x)`, where the value size limit is taken as 2 bytes for this example only.

| Body | Outcome |
| --- | --- |
| `return []`, `return {}`, `return 12`, and `return ''` | value. Each has a canonical text of 2 bytes |
| `return [1.5, 0]` | fault. The brackets fit, and the first item decides before a comma is counted |
| `return [0, 1.5]` | limit. The first item brings the size to 3 |
| `return [[]]` | limit |
| `return {1: 0}` | fault. The key decides before anything of the entry is counted |
| `return {'a': 1.5}` | limit. The key brings the size to 5 before the value is visited |
| `return 123`, and `return 'a'` | limit |
| `return 'ééé'[1:4]`, three bytes that are not valid UTF-8 | limit. The length of a string is tested first |
| `return 'éé'[1:3]`, two bytes that are not valid UTF-8 | fault |

State between calls. A source has the global `seen = []` and a function that appends its input to `seen`. Every call of that function is a fault, because the list is frozen after loading. A function that appends to a list it made itself gives the same value on every call.

Steps. A function with a loop of 1,000 turns over `range(x)` uses 10,020 steps, on every run. With a step limit of 10,021 the outcome is the value 1000. With a limit of 10,020 or 10,019 it is a limit. Straight code with no loop and no call uses 10 steps. One call of a built-in function makes it 20. One call of a function of the source makes it 30. A loop of 3 turns and a comprehension over 3 items use 40 each.

A pair. Each row is the body of `step(state, event)` with the state 1, where the value size limit is taken as 20 bytes for this example only.

| Body | Outcome |
| --- | --- |
| `return (state + 1, 'on')`, and `return [state + 1, 'on']` | value, with the state 2 and the output `"on"` |
| `return (state,)`, `return (state, 'on', 1)`, `return None`, a dict, and `return 'ab'` | fault |
| `return ('a' * 16, 'b' * 16)`, two items of 18 bytes each | value. The pair has no limit of its own |
| `return ('a' * 19, 'on')`, and `return (1, 'a' * 19)` | limit |
| `return (1.5, 'a' * 19)` | fault. The state decides first |
| `return ('a' * 19, 1.5)` | limit. The state decides first |
| `fail('stop')` | error |

A predicate `p(x)`:

| Body | Decision |
| --- | --- |
| `return True`, `return False`, and `return x == 1` with the input 1 | true, false, true |
| `return 1`, `return 0`, `return None`, `return 'True'`, and `return [True]` | Could not decide |
| `fail('no')`, an index out of range, and a loop of 10,000,000 turns | Could not decide |

### 10.4 Function names

`distinct`, `_`, `a1`, `A_b`, `fail` and a name of 64 times `x` are function names. The empty string, `1a`, `a-b`, `a b`, `é` and a name of 65 times `x` are not.

### 10.5 `scope build` without a filter

`IDS` and `LISTS` are the descriptions of section 13.2 of the format document. The scope source has `LISTS` as its inputs and as its outcomes, and `where` null. Its canonical text has 261 bytes, and its hash is `b38380608ac286b5fd19168328bb6e137e94a7e1f5ab9a2c51b5caa3fd5ea413`:

```
{"format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope-source","where":null}
```

The scope that is built is the scope of section 13.3 of the format document, with the hash `6473ffcd362f0c0a609eff095fb2371c2bfb9a4901e86802d848f61a50da0a5a`.

For a gate with the version `0.2.0-dev` and the revision `d59e3c1c9774fd80242256ea9d79e14b626dc7db`, under the default profile of section 10.1, the build record has 370 bytes and the hash `9645ffa2ef5a813eef8ce9ae69b327b34501d499f830c279c3c75008b4d7a513`:

```
{"format":1,"gate":{"revision":"d59e3c1c9774fd80242256ea9d79e14b626dc7db","version":"0.2.0-dev"},"made":"scope","module":null,"profile":"c0a1bd23547c44becf319cc3656e484ef5f569630450feb992c2931fbbe5abcc","result":"6473ffcd362f0c0a609eff095fb2371c2bfb9a4901e86802d848f61a50da0a5a","source":"b38380608ac286b5fd19168328bb6e137e94a7e1f5ab9a2c51b5caa3fd5ea413","type":"build"}
```

The record of the command:

```
{"base":121,"build":"9645ffa2ef5a813eef8ce9ae69b327b34501d499f830c279c3c75008b4d7a513","cases":121,"filtered":false,"outcomes":121,"scope":"6473ffcd362f0c0a609eff095fb2371c2bfb9a4901e86802d848f61a50da0a5a"}
```

The store then holds four objects: the scope source, the profile, the scope and the build record.

### 10.6 `scope build` with a filter

The module has 142 bytes and the object name `82a957f33d6b456f8974da1dc5d0b776a24800a6225dccd48f7d6618a41e82f9`. Each line ends with a line feed, and the lines are indented with spaces:

```
def distinct(x):
    seen = {}
    for item in x:
        if item in seen:
            return False
        seen[item] = True
    return True
```

The scope source is the one of section 10.5 with `where` as `"distinct"`. Its canonical text has 267 bytes and the hash `c26b94a45041e13d8a21c4e4de22d0cd105aa61a0c604f4dd4ad0fd078ea337d`.

The filter keeps 16 of the 121 base inputs: the lists in which no ID stands twice. Their base numbers are `0 1 2 3 5 6 7 9 10 11 18 20 24 28 32 34`. The filter of the scope document is these 121 bits:

```
1111011101110000001010001000100010100000000000000000000000000000000000000000000000000000000000000000000000000000000000000
```

The scope document has 374 bytes and the hash `ad995ce585845dd4bffbc21f0369fb2fec6a6e2f4687029c327d15cb27506feb`. The build record has 432 bytes and the hash `1cd9cc254fa61671eeaa4522e6e2b3865e470af4493e20bc76a874ef89dd7152`:

```
{"format":1,"gate":{"revision":"d59e3c1c9774fd80242256ea9d79e14b626dc7db","version":"0.2.0-dev"},"made":"scope","module":"82a957f33d6b456f8974da1dc5d0b776a24800a6225dccd48f7d6618a41e82f9","profile":"c0a1bd23547c44becf319cc3656e484ef5f569630450feb992c2931fbbe5abcc","result":"ad995ce585845dd4bffbc21f0369fb2fec6a6e2f4687029c327d15cb27506feb","source":"c26b94a45041e13d8a21c4e4de22d0cd105aa61a0c604f4dd4ad0fd078ea337d","type":"build"}
```

The record of the command:

```
{"base":121,"build":"1cd9cc254fa61671eeaa4522e6e2b3865e470af4493e20bc76a874ef89dd7152","cases":16,"filtered":true,"outcomes":121,"scope":"ad995ce585845dd4bffbc21f0369fb2fec6a6e2f4687029c327d15cb27506feb"}
```

The store then holds five objects.

### 10.7 `scope list`

On the scope of section 10.6, written here as `SCOPE`.

`--part cases --count 6`:

```
{"from":0,"items":[{"base":0,"case":0,"value":[]},{"base":1,"case":1,"value":["A"]},{"base":2,"case":2,"value":["B"]},{"base":3,"case":3,"value":["C"]},{"base":5,"case":4,"value":["A","B"]},{"base":6,"case":5,"value":["A","C"]}],"next":6,"part":"cases","scope":"SCOPE","total":16}
```

`--part base --from 3 --count 4`:

```
{"from":3,"items":[{"base":3,"case":3,"value":["C"]},{"base":4,"case":null,"value":["A","A"]},{"base":5,"case":4,"value":["A","B"]},{"base":6,"case":5,"value":["A","C"]}],"next":7,"part":"base","scope":"SCOPE","total":121}
```

`--part outcomes --from 119`:

```
{"from":119,"items":[{"index":119,"value":["C","C","C","B"]},{"index":120,"value":["C","C","C","C"]}],"next":null,"part":"outcomes","scope":"SCOPE","total":121}
```

`--part cases --from 14`:

```
{"from":14,"items":[{"base":32,"case":14,"value":["C","A","B"]},{"base":34,"case":15,"value":["C","B","A"]}],"next":null,"part":"cases","scope":"SCOPE","total":16}
```

`--part cases --from 16` gives `"items":[]` and `"next":null`. `--part cases --from 17` gives `{"problem":"out of range"}`. `--from 9007199254740992` is a wrong command line.

Where a page ends. A scope has 17 outcomes, and each is a string whose canonical text has 65,536 bytes. Sixteen of them have 1,048,576 bytes together.

| Options with `--part outcomes` | `items` | `next` |
| --- | --- | --- |
| `--count 1000` | the 16 items from 0 | 16 |
| `--count 16` | the 16 items from 0 | 16 |
| `--count 15` | the 15 items from 0 | 15 |
| `--from 1 --count 1000` | the 16 items from 1 | null |
| `--from 16 --count 1000` | the one item 16 | null |
| `--from 17 --count 1000` | none | null |
| `--from 18 --count 1000` | the problem `out of range` | |

### 10.8 Scopes that cannot be built

| Scope source | Record |
| --- | --- |
| `LISTS`, with a filter that returns `False` for every input | `{"at":null,"problem":"scope cannot be built","reason":"filter keeps nothing"}` |
| `LISTS`, with a filter that returns 1 for the input `["A","A"]` and `True` otherwise | `{"at":4,"problem":"scope cannot be built","reason":"filter could not decide"}` |
| `LISTS`, with the filter `return x[0] != x[1]`, which stops with an error for the empty list | `{"at":0,"problem":"scope cannot be built","reason":"filter could not decide"}` |
| Inputs `{"form":"int","min":0,"max":100000}` | `{"at":null,"problem":"scope cannot be built","reason":"too many cases"}` |
| Inputs `{"form":"int","min":0,"max":99999}`, outcomes `{"form":"int","min":0,"max":50}` | `{"at":null,"problem":"scope cannot be built","reason":"too many pairs"}` |
| The same inputs, outcomes `{"form":"int","min":0,"max":49}` | Built: 100,000 cases and 50 outcomes |
| Outcomes: the one string of 65,535 times `a` | `{"at":null,"problem":"scope cannot be built","reason":"value too large"}` |
| Outcomes: the one string of 65,534 times `a` | Built |
| Outcomes: `{"form":"bool"}` inside 33 tuples of one item each | `{"at":null,"problem":"scope cannot be built","reason":"value too deep"}` |

Largest depth of a description: `IDS` 0, `LISTS` 1, a list of `LISTS` 2, a list of `{"form":"bool"}` with `max_len` 0 has 1, `{"form":"values","values":[[1,[2]],3]}` 2, a tuple of an int and `LISTS` 2, a record with one field of `{"form":"bool"}` 1, and a tuple with no items 1.

### 10.9 Problem records of stage 2

Each record is shown without its line feed. The number of bytes includes the line feed.

| Record | Bytes | Exit status |
| --- | --- | --- |
| `{"option":"--source","problem":"input file cannot be used"}` | 60 | 2 |
| `{"option":"--source","problem":"document is not valid"}` | 56 | 2 |
| `{"problem":"profile does not fit this gate"}` | 45 | 2 |
| `{"problem":"module mismatch"}` | 30 | 2 |
| `{"column":null,"line":null,"message":"the function distinct is missing","option":"--module","problem":"source does not load","step":"functions"}` | 145 | 2 |
| `{"option":"--scope","problem":"unknown object"}` | 48 | 2 |
| `{"option":"--scope","problem":"wrong kind of object"}` | 54 | 2 |
| `{"problem":"out of range"}` | 27 | 2 |
| `{"problem":"workers unavailable"}` | 34 | 4 |
| `{"at":17,"problem":"no result"}` | 32 | 4 |
| `{"at":null,"problem":"no result"}` | 34 | 4 |
| `{"problem":"time limit reached"}` | 33 | 4 |

### 10.10 The version record of a gate of stage 2

```
{"format":1,"go":"go1.26.10-X:nodwarf5","interpreter":"v0.0.0-20261021141710-4f4267fb140d","revision":"d59e3c1c9774fd80242256ea9d79e14b626dc7db","version":"0.2.0-dev"}
```

## Terms of stage 3

Sections 11 to 23 are stage 3. Sections 11 to 18 are the gate core: agreement sources, tables, questions, adoption, check records, releases and calls. Sections 19 to 23 are the verification layer: the service that owns the store, its socket, the console, the adapter for assistants and the commands of the build.

Stage 3 changes no byte of a document, hash or verdict of `format.md`. Its changes to the text of stages 1 and 2 are listed at the end of this document. A section number such as "format 7.2" refers to `format.md`; a section number without a prefix refers to this document.

Stage 3 uses these terms:

- A text is a string of valid UTF-8 of at most 4,096 bytes. A text is written by a model or a person and has no authority. The gate stores it unchanged. Wherever the gate prints or returns it for display, it escapes it by section 9.1 and labels it (section 19.4).
- A uid is a whole number from 0 to 4,294,967,295: an account of the operating system.
- A project name or task name is a string of 1 to 64 characters from `a-z`, `0-9` and `-`, which starts with a letter. A task reference is `PROJECT/TASK@N`, with `N` a whole number of 1 or more.
- H is a hash (format section 2). O is an outcome reference: `{"kind":"value","index":J}` for the value with index `J` of the outcome scope, or `{"kind":"error"}`.


## 11. Agreement sources

A candidate agreement is an agreement source document plus a Starlark module that holds its predicates.

```
{"format":1,"type":"agreement-source","request":TEXT,"scope":H,"module":M,
 "clauses":[{"name":NAME,"about":"value"|"error","predicate":FN,"statement":TEXT}, ...],
 "notes":TEXT}
```

- `scope` is the hash of a scope document of kind function (format 7.1) that is in the store.
- `module` is the name of the object that holds the source of the predicates (section 5.1).
- `clauses` holds 0 to 64 clauses. Every `name` is a name (format section 4) of at most 56 characters, so that the combined name of section 14 always fits; the names are all different, and none is `gives an outcome`. `predicate` is a function name (section 5.3). A value clause needs `p(x, y)` and an error clause needs `p(x)`. Two clauses may name the same function.
- `request`, `statement` and `notes` are texts.

The document is well formed exactly when these rules hold and it passes format section 4.

## 12. Building an agreement source into tables

The gate loads the module once in a worker of the role "predicates" (section 7.1) and checks that every named predicate is there (section 5.3). Then, for every case `i` in case order, and for every clause in its order:

- a value clause: for every value `y_j` of the outcome scope in index order, it calls `p(x_i, y_j)`;
- an error clause: it calls `p(x_i)`.

Every call must give the outcome kind value with the value `true` or `false` (section 5.5). The bit is 1 for `true`. Any other outcome stops the build with the problem `predicate cannot decide` and the field `at`: `{"clause":NAME,"case":I,"outcome":O or null}` for the first such call in the order above. A source that does not load stops the build as section 5.1 says. No result in any call stops the build with `no result` (section 5.5). The whole build runs under `totals.build_ms` of the profile.

A build that succeeds gives the tables document of format 7.2, with the clauses in the order of the source, and a build record (section 8) with `made` "tables", `result` the hash of the tables, `source` the hash of the agreement source, and `module` its module. The same source, scope, module and profile always give the same tables and the same build record.

## 13. Tabulating an artifact

An artifact source is an object that holds a Starlark module with the function `run(x)` (section 5.3). The gate loads it in a worker of the role "artifact" and, for every case `i` in case order, calls `run(x_i)`. The outcome is the outcome of section 5.5: value, error, fault or limit. No result in any call stops the tabulation with `no result`, and no table is written. The tabulation runs under `totals.tabulate_ms`.

A tabulation that succeeds gives the artifact table of format 7.4 and a build record with `made` "artifact-table", `result` the hash of the artifact table, `source` the hash of the scope, and `module` the artifact source.

## 14. The agreement

The agreement is the document a maintainer adopts. It holds everything the agreement hash must cover.

```
{"format":1,"type":"agreement","request":TEXT,"scope":H,"tables":H,"coverage":H,
 "candidates":[H, ...],"clauses":[{"name":NAME,"statement":TEXT}, ...],
 "decisions":[D, ...]}

D = {"seq":S,"kind":"accept"|"reject"|"later","case":I,"outcome":O or null,
     "replaces":S2 or null,"relayed_by":UID or null}
```

- `tables` is the hash of the tables document, whose `scope` is `scope`. `coverage` is the hash of a coverage document (format 7.3) of those tables.
- `candidates` lists the agreement sources that the tables combine, in the order in which they were added to the task.
- `clauses` gives every clause of the tables, in their order, with its statement from the source it came from. When the tables combine more than one source, a clause is named `c<k>: <name>`, where `k` counts the entries of `candidates` from 1.
- `decisions` is the whole decision log in order, replaced decisions included. `seq` counts from 0. `outcome` is null exactly for `later`. `replaces` names an earlier decision on the same case that was not replaced before. `relayed_by` is the uid of the assistant account that relayed the answer first, or null when the maintainer made the decision on the console. Every decision in the log was made or confirmed by the maintainer: an unconfirmed relayed answer is never in an agreement.

The agreement hash is the hash of this document. Its well-formedness is structural: the rules above, and that `scope`, `tables` and `coverage` fit together. The adoption rules (section 16) say whether it can be adopted.

## 15. Questions

For an open draft, the next question is the first case in case order on which the candidates that agree with every decision so far do not all allow the same set of outcomes, among cases on which no decision stands. Its options are the different allowed sets, each with the candidates that have it, ordered by the earliest candidate. An answer names one or more outcomes: each named outcome is accepted, and every other outcome shown in any option is rejected. An outcome that no option shows may be named: that is "none of these". In this stage an answer names exactly one outcome, because a case with more than one allowed outcome cannot be adopted (section 16, rule 3). The service refuses an answer with more than one outcome as `request invalid`, from the maintainer and when an assistant relays it. "Decide later" records one decision of kind `later`. An answer that an assistant relays narrows the next question at once (section 21.3), and it counts as a decision only when the maintainer confirms it (section 21.8).

## 16. Freeze and adoption rules

To freeze a draft, the gate combines the candidates that agree with the decisions in force. With one, the tables are that candidate's tables, unchanged. With more, the clauses of each are kept under the names of section 14. A case is open when those candidates do not all allow the same set, or when a `later` decision stands on it. The gate writes the coverage document and the agreement document.

Adoption is refused unless, in this order:

1. every covered case has at least one allowed outcome;
2. every decision in force agrees with the tables (an accepted outcome is allowed, a rejected one is not), and the case of every `later` decision in force is open;
3. no covered case has more than one allowed outcome (this stage has no permissions);
4. at least one case is covered.

The coverage line of the printout is exactly `N of M cases can be called, K are open and will be refused`.

## 17. Check records

```
{"format":1,"type":"check","agreement":H,"source":H,"artifact_table":H,
 "verdict":V,"profile":H,"gate":{"version":VER,"revision":REV,"binary":H}}
```

- `agreement` is the agreement hash; `source` the artifact source; `artifact_table` its table, built under `profile` by this gate.
- `verdict` is the verdict of format section 8 for the scope, tables and coverage of the agreement and that artifact table, written as the verdict record of format 11.5.
- `gate` is as in a build record, plus `binary`: the SHA-256 of the running executable, which the service reads once from `/proc/self/exe` at start. Two programs with the same version and revision but other bytes have different identities. Stage 2 build records do not change.

The service uses the gate's default profile (section 6) for every build, tabulation and check, and stores it once.

A check record has no time in it. The same inputs and gate give the same record.

## 18. Releases and calls

```
{"format":1,"type":"release","project":P,"task":T,"revision":N,"adoption":H,
 "receipt":H,"check":H,"artifact_table":H}
```

A release is written only by acceptance (section 21.6). A call names a release and an input value:

1. The input is a task value, and the scope has a case for it (format 7.1: in `inputs`, and kept by the filter). Otherwise the call is refused with `out of scope`.
2. The case is covered. Otherwise `case open`.
3. For every call, the service reads through the store reader (section 2.3): the release, its receipt, its check record and its artifact table, and the agreement with its scope, tables and coverage documents. Each must still name the same adoption entry, source, table, agreement, gate binary and profile. A document that is absent, unsafe or does not match its name gives `evidence missing`, also after earlier calls on the same release succeeded. Nothing is cached between calls.
4. The answer is the outcome of that case in the artifact table of the release. A check whose verdict is `accepted` guarantees that this outcome is allowed. No generated code runs at call time.


## 19. Places, accounts and the trust file

### 19.1 Places

The socket gets its group from the service, not from the directory, because not every machine keeps the setgid bit of a directory for a socket made in it. The service binds the socket under the file creation mask 0177, so it starts at mode 0600, then sets its group to the client group and its mode to 0660, and only then accepts. The service account is a member of the client group for this reason.

| Place | Owner, group, mode | Holds |
| --- | --- | --- |
| `/opt/reliance/bin` | the administrator (root), 0755 | `reliance` and `reliance-mcp`. Nothing runs from a checkout |
| `/etc/reliance` | root, 0755 | `trust.json`, owned by the maintainer account, mode 0644 |
| `/var/lib/reliance/store` | the service account, 0700 | the store of stage 1, with the layer files of section 20 |
| `/var/lib/reliance/sock` | the service account and the client group, 0750 | the socket `service.sock`, the service account and the client group, 0660 |

No client account can write `/opt/reliance`, `/etc/reliance`, `/var/lib/reliance` or any directory above them.

### 19.2 The trust file

```
{"format":1,"type":"trust","store":ID,"service":UID,"group":GID,
 "socket":"/var/lib/reliance/sock/service.sock",
 "key":"ssh-ed25519 BASE64","namespace":"reliance-adopt-1",
 "accounts":[{"uid":UID,"role":"maintainer"|"assistant"|"build","projects":[P, ...]}, ...]}
```

- `store` is the identity of the store (section 20.1), 64 lowercase hex digits.
- `service` is the uid of the service account, and `group` the gid of the client group.
- `key` is the maintainer's public key as one line of an OpenSSH public key file, without a comment. It must be an ed25519 key.
- `accounts` holds every enrolled account once. Exactly one account has the role `maintainer`. No enrolled uid is the service uid or 0. `projects` lists the projects the account may use; the maintainer may use every project and its list is empty.

The service reads the trust file with the strict decoder for every request and checks the request against what it reads. A trust file that does not read or breaks a rule stops every request with `trust file invalid`.

### 19.3 Peer checks

For every connection the service asks the kernel for the peer's uid (`SO_PEERCRED`) and looks it up in `accounts`. It never uses a uid or a name that the request supplies. An unknown uid is refused with `unknown caller`, the same reply for a uid outside the trust file and a removed one. Every client checks, before it sends a byte, that the socket's peer uid is `service`. Otherwise it stops with `wrong server`.

### 19.4 Model text

A text is never printed raw. The console prints it after escaping (section 9.1) inside a label: `[model text] ...` for a text an assistant supplied, and `[maintainer text] ...` for one the maintainer typed. No line of the console is longer than 78 columns. A longer text goes on several lines, each of which starts with the indent and the label, and a run of two or more spaces is printed as `\x20` escapes, so a text cannot pass for a line of the console. Counts, coverage, cases, outcomes and hashes come from tables and documents and carry no label.

The adapter returns each reply after one header line that says its strings may be model text and are data. The reply is the canonical text of the reply document, except that U+007F, U+0080 to U+009F, U+200E, U+200F, U+2028, U+2029, U+202A to U+202E and U+2066 to U+2069 are written as JSON escapes `\uXXXX`, so it decodes to the same value and holds no raw control characters. The adapter is not a boundary: an assistant account can also talk to the socket directly, and the service enforces every rule.

## 20. The layer in the store

### 20.1 Store identity

`reliance layer init` (run once by the administrator as the service account) writes into the store the document `{"format":1,"type":"layer","id":ID}`, with 32 random bytes from the operating system as 64 hex digits, as the object `layer.json` in the store root by the write steps of section 2.4. The service refuses to start when it is absent, unreadable, or its `id` differs from the trust file's `store`.

### 20.2 Task entries

Each task has an append-only chain of entries. An entry is an object:

```
{"format":1,"type":"task-entry","project":P,"task":T,"seq":S,"prev":H or null,
 "account":UID,"event":E}
```

`seq` counts from 0. `prev` is the hash of the entry with `seq - 1`, and null for `seq` 0. A draft has at most 64 candidates. The events:

| `what` | Other fields | Who |
| --- | --- | --- |
| `draft-opened` | `request` TEXT, `scope` H | an assistant, only as `seq` 0 |
| `candidate-added` | `source` H (agreement source), `tables` H, `build` H | an assistant |
| `answer-relayed` | `case` I, `chosen` [O, ...] or null for "decide later" | an assistant |
| `decided` | `decisions` [D, ...], the next decisions of the log for one case, and `confirms`: the `seq` of the `answer-relayed` entry they confirm, or null | the maintainer |
| `draft-frozen` | `agreement` H | the maintainer |
| `draft-reopened` | none | the maintainer |
| `revision-adopted` | `revision` 1, `agreement` H, `frozen` H (the freeze entry), `challenge` HEX64, `signature` the armored text | the maintainer |

A draft is frozen when its last entry is `draft-frozen`. A frozen draft takes only `revision-adopted` or `draft-reopened`. This stage has one revision per task: after `revision-adopted` the task takes no entry, and every request that would append one is refused with `task adopted`.

### 20.3 The registry

The store root holds `registry.json`, the one file of the layer that is replaced:

```
{"format":1,"type":"registry","tasks":[{"project":P,"task":T,"head":H,"entries":N,"damaged":false}, ...],
 "receipts":[H, ...],"releases":[H, ...]}
```

`tasks` is in ascending order of project, then task. The registry is made only by `reliance layer init` (section 20.1), which refuses when `layer.json` or `registry.json` exists. When `registry.json` is absent or does not read, every operation is refused with `store not initialized`, opening a task included.

An append, a receipt and a release are each one transaction under the store lock (section 2.4): read the registry once; check the head, the trust file and the rules of the operation; write the new objects (section 2.3); write the new registry to a file in `tmp/`, flush it, rename it over `registry.json`, and flush the store root. Only then does the service reply. The rename is the point of commit. A failure before it commits nothing and gives `machine failure`; the caller reads the state again before it retries. An object that no committed registry reaches is ignored.

Before it uses a task, the service checks its chain from `head` back to `seq` 0: every entry is there, its hash is right, `prev` and `seq` link up, `project` and `task` match, and the count equals `entries`. A task that fails is damaged: the service sets `damaged` to true in the registry and refuses every request on it, and every call on its releases, with `task damaged`. A damaged task stays damaged, and its name can never be opened again. This stage does not repair or move a damaged task.

### 20.4 Adoption statement and signature

The statement is the canonical text (format section 2) of

```
{"format":"reliance-adoption-1","store":ID,"project":P,"task":T,"revision":1,
 "agreement":H,"frozen":H,"challenge":HEX64}
```

The service rebuilds it from its own state. The signature is the armored text that `ssh-keygen -Y sign -n reliance-adopt-1` gives over exactly those bytes. It is checked against the key of the trust file by the signature profile below. A challenge is 32 random bytes, kept in memory only, bound to the store, the project, the task, the revision and the freeze entry; one open challenge per task; a new one replaces the old; it expires after 600 seconds; a restart drops all. The challenge is consumed only when the registry that names the adoption entry commits. If the transaction fails, the challenge is dropped, and the console asks for a new one. Every later use of the task's revision checks the signature of its adoption entry again, and an entry that fails makes the task damaged.

The signature profile is narrower than what OpenSSH accepts, on purpose. Below, a "string" is an SSH string: a 4-byte unsigned length in network byte order, followed by that many bytes.

- The armored text is between the lines `-----BEGIN SSH SIGNATURE-----` and `-----END SSH SIGNATURE-----`, at most 4,096 bytes in all, with standard base64 in between.
- The decoded blob is, in this order: the 6 raw bytes `SSHSIG` with no length prefix; the version as a 4-byte unsigned integer in network byte order, which must be 1, with no length prefix; then five strings: the public key, the namespace, the reserved field, the hash algorithm and the signature. Every byte must be used. A length that runs past the end is an error.
- The public key string holds two strings: `ssh-ed25519`, then exactly 32 bytes. It must equal the key of the trust file byte for byte. No certificates, no security keys and no other algorithm are accepted.
- The namespace must be `reliance-adopt-1`. The reserved field must be empty. The hash algorithm must be `sha512`.
- The signature string holds two strings: `ssh-ed25519`, then exactly 64 bytes. The algorithm names of the key and the signature must match.
- The signed bytes are the 6 raw bytes `SSHSIG`, then four strings: the namespace, the reserved field, the hash algorithm and the SHA-512 digest of the statement. They are checked with `crypto/ed25519` of the Go standard library, only after every length is checked.
- Every malformed input is refused without a panic, without a change to the store, and without trying a weaker check.

### 20.5 Receipts

```
{"format":1,"type":"receipt","project":P,"task":T,"revision":1,"adoption":H,
 "source":H,"artifact_table":H,"check":H,"binary":H,"profile":H,"account":UID,
 "verdict":"accepted"|"rejected"}
```

`adoption` is the hash of the task's adoption entry. A receipt is written only after a finished check, and its hash is added to the registry's `receipts`. The same source, adoption, account, gate and profile give the same receipt, and it is listed once.

## 21. The socket messages

### 21.1 Framing

A client opens a connection, writes one request, reads one reply, and closes. A request is the canonical text of a request document followed by one `\n`, at most 1,048,576 bytes in all. The frame ends at the first `\n`: the service reads up to it and does not wait for more bytes. No `\n` within the limit gives `request too large`; a connection with no complete request after 10 seconds is closed with no reply. A reply is the canonical text of a reply document and one `\n`, at most 4,194,304 bytes; the service then closes. A reply that would be larger is refused with `reply too large`. The service serves at most 64 connections at one time, and at most 8 from one uid; a connection over either limit is closed at once, with no read and no reply.

```
{"format":1,"type":"request","op":OP, ...fields of the op}
{"format":1,"type":"reply","ok":true, ...fields}
{"format":1,"type":"reply","ok":false,"refusal":REASON,"detail":TEXT or null}
```

In requests and replies, an outcome is written as the record of format section 6 (`{"kind":"value","value":V}` or `{"kind":"error"}`), not as the index form O. The service turns one into the other without loss, because a value of the outcome scope has exactly one index. The package comment of `internal/proto` gives the exact fields of every request and reply.

A SOURCE is a string of valid UTF-8 of at most the profile's `source_bytes`. It is program text, not a text in the sense above, and the 4,096-byte bound does not apply.

Every client (the console, the adapter and the two build commands) has a deadline for the whole exchange, from connect to the reply's final `\n`: 30 seconds for `read`, `review`, `decide`, `freeze`, `reopen`, `challenge`, `adopt`, `accept` and `call`, and the profile's `totals.build_ms` or `totals.tabulate_ms` plus 30 seconds for `propose` and `submit`. When it passes, the client closes the connection and reports `{"problem":"service unavailable"}`; the build stops without a pass.

Every successful reply about a task carries `head`, the hash of its last entry. A refusal carries no head and no other field of the task, so `unknown task` and `not allowed` tell a caller nothing about a task it may not see.

### 21.2 Roles and operations

| Role | Operations |
| --- | --- |
| assistant | `propose`, `read`, `submit` |
| maintainer | `read`, `review`, `decide`, `freeze`, `reopen`, `challenge`, `adopt` |
| build | `accept`, `call` |

Any other operation from an account is refused with `not allowed`, before its fields are read. An unknown `op` is refused with `unknown operation`. A project the account may not use and a task that does not exist both give `unknown task`.

### 21.3 `propose` (assistant)

Fields: `project`, `task`, `expects` (H, or null for a new task), and exactly one of:

- `open`: `{"request":TEXT,"scope_source":DOC,"scope_module":SOURCE or null}`. The scope source is an input of section 9.2; the gate builds it by section 9.3. Allowed only with `expects` null and a task name never used. A scope that is not of kind function is refused with `kind not supported` before anything is built or appended.
- `candidate`: `{"source":DOC,"module":SOURCE}`, where `DOC` is an agreement source without the fields `scope` and `module`; the service fills `scope` from the draft and `module` from the stored module text, then builds it (section 12).
- `answer`: `{"case":I,"chosen":[O, ...] or null}` for the current question. A case that is not the case of the current question is refused with `not the question`.

The service appends only when `expects` is the head; otherwise it refuses with `stale state` and appends nothing. Reply: `head`, `candidates` (number), `alive` (number that agree with every answer so far, relayed ones included), and `question` (the case, its input value, and the options with their outcomes and the numbers of their candidates) or `ready` true when there is none.

### 21.4 `read` (assistant, maintainer)

Fields: `project`, `task`, `revision` (1), and `part`:

- `"summary"`: the state (`in force` or `damaged`), the adoption entry hash and the fingerprint of the key, the agreement hash, the list of documents of the agreement (the agreement, scope, tables and coverage documents, each with its hash and length in bytes), the coverage line, and the number of decisions and clauses.
- `{"chunk":H,"offset":N}`: at most 262,144 bytes of the canonical text of one of those documents, from byte `N`. The reply holds `data` (those bytes in standard base64), `offset`, `length` (bytes in this chunk), `total` (bytes of the document) and `end` (true when `offset + length` equals `total`). A chunk may end inside a character; the bytes are exact. The caller joins the chunks and checks each hash.
- `{"rows":FROM,"count":C}`: for cases `FROM` to `FROM + C - 1`, with `C` at most 256: the case, the input value, `open` (true or false) and the allowed outcomes (empty for an open case). A convenience; the documents are the agreement.
- `{"receipts":PAGE}`: the caller's own receipts for the task, 64 per page.

### 21.5 `submit` (assistant)

Fields: `project`, `task`, `revision` (1), `source` (a SOURCE holding `run(x)`). The revision must be in force when the request arrives. The service stores the source, tabulates it (section 13), checks it (section 17), and writes the check record and the receipt. Reply: the receipt hash, the source hash, the verdict, and for a rejected verdict, for each refuted clause, its name, `count`, and the first violating case with its input value, the artifact's outcome and the allowed outcomes. A source that does not load gives the verdict `structural` with the problem of section 5.1, and no receipt. No result gives the refusal `no result`, no receipt, and a retry runs the check again.

### 21.6 `accept` (build)

Fields: `project`, `task`, `revision`, `source` (the SHA-256 of the source bytes in the build's checkout). Under the store lock, as one step, the service refuses with the first reason that applies, in this order:

`unknown caller`, `unknown task`, `task damaged`, `no revision in force`, `revision replaced` (the named revision is not 1), `no receipt for these bytes`, `evidence missing`, `check refuted`.

First the service looks for a receipt that the registry lists with this adoption entry, this source hash, this gate binary and this profile; none gives `no receipt for these bytes`. Then it reads the receipt, its check record, the artifact table and the agreement's documents through the store reader, and checks that the check record names the same agreement, source, artifact table, binary and profile; any failure gives `evidence missing`. Then the verdict of the check record must be `accepted`, or the reason is `check refuted`. A source that did not load or a check with no result never made a receipt, so such bytes give `no receipt for these bytes`. Otherwise it writes a release (section 18) if none exists for that receipt, adds it to the registry, and replies with the release hash and the release document.

### 21.7 `call` (build)

Fields: `release` (H) and `input` (a value). Refusals, in order: `unknown release` (also for a release of a project the account may not use, or one the registry does not list), `task damaged`, `evidence missing`, `out of scope`, `case open`. Reply: `outcome` (as format 6), `case`, `revision`, `input_hash` (the hash of the input value's canonical text) and `outcome_hash` (the hash of the outcome record's canonical text).

### 21.8 Maintainer operations

- `review`: `project`, `task`. Reply: the draft's state, the candidates with their sources' texts and their alive flags, every relayed answer not yet confirmed with the options of its case (in the form of a question's options), the question, and for a frozen draft the printout of section 22.2.
- `decide`: `project`, `task`, `expects`, `case`, `chosen` ([O, ...] or null for "decide later") and `confirms` (the `seq` of an unconfirmed `answer-relayed` entry for the same case, or null). The service turns the choice into decisions by section 15 and appends `decided`. A relayed answer is confirmed only by a `decided` entry whose `confirms` names it. The maintainer may confirm it with other outcomes than were relayed. Until confirmed, a relayed answer narrows the candidates for the next question only (section 15) and is in no agreement. A case that already has a decision in force cannot be decided again in this stage: the refusal is `already decided`, and a wrong answer needs a new task.
- `freeze`: `project`, `task`, `expects`. Refused with `relayed answer unconfirmed` while one is, and with `nothing to freeze` when no candidate agrees with the decisions in force. Appends `draft-frozen`.
- `reopen`: `project`, `task`, `expects`. Appends `draft-reopened`.
- `challenge`: `project`, `task`, `expects` (the freeze entry the console showed) and `agreement` (the agreement hash it showed). Refused with `stale state` unless the freeze entry is the head and names that agreement. For a frozen draft that passes the adoption rules it makes the challenge and replies with the statement bytes. Otherwise it refuses with `adoption rule N`.
- `adopt`: `project`, `task`, `expects`, `challenge`, `signature`. Under the store lock, as one step: the challenge is open, not expired, bound to the current freeze entry, which is still the head; the statement is rebuilt; the signature verifies; then `revision-adopted` is appended. Refusals, in order: `task adopted`, `stale state`, `challenge invalid`, `signature invalid` (with the reason of the profile). Every maintainer mutation (`decide`, `freeze`, `reopen`, `adopt`) checks `expects` against the head inside the same transaction as its write.

## 22. The commands of the layer

### 22.1 `reliance service`

Runs as the service account. Reads the trust file, checks that the store is the one it names (section 20.1), makes the socket with the modes of section 19.1 before it accepts, and serves until it is stopped. At start it checks every enrolled assistant and build account as far as an account without rights can: it is not the maintainer, the service or uid 0, and none of its groups other than the client group owns a place of section 19.1 or the maintainer's home. It does not start when one fails, when its effective uid is not `service`, or when `service` is 0.

The service runs workers for one request at a time, and one tabulation or scope build starts at most `totals.workers` of them. A request that needs workers (`propose` with `candidate`, `propose` with `open` when the scope source has a filter, and `submit`) waits for the one before it for at most 60 seconds. Then it is refused with `service busy`, and nothing is appended. A request that needs no workers never waits for them.

`reliance layer check` runs as the administrator, because only the administrator can see sudo rules. It fails when: an enrolled account (the maintainer included) has a sudo rule (`sudo -n -l -U ACCOUNT`); an assistant or build account is in a group other than its own and the client group; a place of section 19.1, or a directory above it, has another owner or mode than that section gives, or is writable by an account other than its owner; an installed program is not owned by root or is writable by group or others; the trust file is not owned by the maintainer with mode 0644; the maintainer's key file is not mode 0600 in a home of mode 0700; `service` is 0; or the client group has a member that is neither an enrolled account nor the service account. The key file is the private key in the maintainer's `.ssh` folder whose public key file, the same name with `.pub`, holds the key of the trust file. Only the key type and the key of the first line of that file are compared, because its comment is free text that `ssh-keygen` writes as one space when it is empty. Setup runs it before the service starts, and the demonstration saves its output.

### 22.2 `reliance review`

Runs as the maintainer, on a terminal. It shows the draft, the question with every option as rows of input and outcome, and the relayed answers, each with the options of its case. The maintainer confirms a relayed answer as relayed, with an option of its own, or as decide later. It sends `decide`, `freeze` and `reopen`. In this stage an answer is one option with one outcome; an option with more than one outcome is marked as one that cannot be adopted. For a frozen draft it prints: the store identity, the agreement hash, the scope with its count, the coverage line, every clause with its statement labeled as model text and up to five rows of its table, spread from its first to its last covered case, a warning when the draft has one candidate or no decision, and the decision log with, for each decision, whether it was relayed first and from which account. To adopt, it asks for a challenge with the freeze entry and agreement hash it showed. Before it signs, it decodes the statement and checks that its store, project, task, revision, agreement and freeze entry equal what it showed; any difference stops it, and the maintainer must review again. It then runs `/usr/bin/ssh-keygen -Y sign -f KEY -n reliance-adopt-1` on the statement bytes, with `KEY` from its option `--key`, and sends `adopt`. It runs no other signing program.

### 22.3 `reliance-mcp`

Runs as the account of the assistant that starts it, over standard input and output, speaking MCP. It offers exactly three tools, `propose`, `read` and `submit`, whose arguments are the fields of sections 21.3 to 21.5 without `format` and `type`. It finds the socket only through `/etc/reliance/trust.json`, checks the server's uid, forwards one request per tool call, and returns the reply as section 19.4 says. It has no other tool, no network listener and no fallback.

### 22.4 `reliance accept` and `reliance call`

Both follow section 1: named options, one record on standard output, and a `problem` field exactly when the exit status is not 0. They run as the build account.

- `reliance accept --task PROJECT/TASK@N --source FILE` hashes the file as data and sends `accept`. Success: the record `{"release":H,"document":RELEASE}`, status 0.
- `reliance call --release H --input FILE` reads one value from the file with the strict decoder and sends `call`. Success: `{"case":I,"input_hash":H,"outcome":O,"outcome_hash":H,"release":H,"revision":N}`, status 0. A value `false` is an outcome like any other.
- A refusal of the service: `{"problem":"refused","refusal":R}`, status 1 (section 1.3).
- No connection, a wrong server, or a reply that does not read: `{"problem":"service unavailable"}`, `{"problem":"wrong server"}` or `{"problem":"reply invalid"}`, status 4.

The protected build runs only these two, from `/opt/reliance/bin`, and stops on any status other than 0. It has no fallback.

### 22.5 `reliance layer init` and `reliance layer check`

`reliance layer init --store PATH` runs as the service account on a store made by `store init`. It writes `layer.json` and an empty registry and prints `{"store":ID}`. It refuses with `{"problem":"layer exists"}`, status 2, when either file exists; it never overwrites an identity or a registry.

`reliance layer check` is described in section 22.1. It prints `{"checked":N}` with the number of accounts it checked, or `{"problem":"setup not safe","faults":[TEXT, ...]}` with status 2.

## 23. Limits of this stage

Stated in every report of the demonstration:

- A registry put back to an older copy, or removed and made again with `layer init` after removing `layer.json`, is not detected. Retired task names and the one-revision rule hold only for an intact registry. The store as a whole has the limit of spec 6.7.
- `reliance layer check` sees the setup at the time it runs. A change after it is not detected, and access control lists are not read.
- A decision cannot be replaced. A wrong answer needs a new task.
- One machine, one store and one revision per task. Withdrawal and the rules for replaced revisions are not in this stage.
- The registry keeps the receipts of every project in one list that only grows, and every request reads it. Many submissions slow every project, and a registry past 64 MiB no longer reads.
- The console shows up to five rows of each clause, not the whole table. With one candidate no question is asked, so the maintainer reads only the statements and those rows.
- A change of the key in the trust file damages every adopted task for good, because the service checks each adoption signature against the key the trust file holds now.
- Workers run as the service account, which owns the store, so the store rests on the worker restriction of section 7.
- `reliance layer check` reads accounts and groups only from `/etc/passwd` and `/etc/group`, not from other sources such as LDAP.
- `reliance accept` hashes the file it is given. The build must accept a copy that only it can write, and build from that copy.
- The maintainer account owns the trust file and holds the signing key, so no assistant and no other untrusted code may run as it. The demonstration's key has no passphrase.
- The demonstration runs programs from its checkout as root, so the checkout must be writable only by the administrator.

## Changes to earlier stages

Stage 2 makes these changes to the text of stage 1.

1. Section 1.3, added after the table. A process that was ended by a signal has no exit status of the table, and it gives no assurance that it read its input to the end.
   - When the Go runtime itself fails, the gate ends by the signal SIGABRT and writes no core file. Examples are memory that ran out and a fault inside the runtime. A process can also be ended by another signal from outside.
   - A command that writes one record: the caller has a result only with the complete record and the exit status that goes with it.
   - `judge`: each verdict line that is complete, with its line feed, stands for its input line. A line without its line feed is dropped. A caller that needs every verdict needs exit status 0 and one verdict for each input line.
   - A command that writes to a store can have written before it was ended. Section 2.4 says what that leaves.
2. Section 1.2, added to the paragraph on standard error. The text that the Go runtime writes when it fails is not written by the gate's own code. The rule on printable ASCII does not hold for it.
3. Section 2.3 and the row `evidence missing` of section 1.4. When the name of an object comes from the command line and no file is at its place, the problem is `unknown object` (section 9.2), with exit status 2. `evidence missing` stays the problem for an object that another object or a file of the store names, and for an object that is there and cannot be used.
4. The first line of the document names stages 1 and 2, and the table of stages is unchanged.

Stage 3 makes these changes to the text of stages 1 and 2.

1. Section 7.2, step 2. The worker finds the size of its address space by reading the first number of `/proc/self/statm`. It opens that file read-only with raw system calls, reads it and closes it at once, all before step 4. It changes no limit to find the size. A value of `worker_bytes` smaller than one page fails step 2, because the kernel counts the address space in whole pages, so such a limit allows no new mapping.
2. The first line of the document names stages 1, 2 and 3, and the table of stages has a row for stage 3.
3. The table of stages names stage 4 as licenses and computed tables, the review protocol that sections 4 and 5 of the paper in `paper/` design, and stage 5 as handlers. A row after stage 3 is a plan. Its text is fixed when its stage is written.
