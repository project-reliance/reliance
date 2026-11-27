# Data format

Revision 2. Format number 1.

This document fixes how the tool writes and names its data: values, hashes, scopes, tables, the two exact checks, their verdicts, and the sample stream. Two independent programs implement it, the gate and a second checker. They must agree byte for byte.

A change to this document makes a new revision. A change that alters a byte of any document, hash or verdict also raises the format number, and both programs change together.

This revision covers finite scopes: functions and event handlers whose cases can all be listed. Section 15 names what is left for later revisions. Section 16 lists what each revision changed. The store of the gate, its other commands and its other documents are described in `interface.md`.

## Terms

| Term | Meaning |
| --- | --- |
| Gate | The trusted program. It checks artifacts against agreements, and it is the only way to call a released artifact. |
| Second checker | An independent program that implements this document and nothing else. It exists to test the gate. |
| Lab | The experiment code. Nothing it says is trusted. |
| Agreement | The adopted statement of what a component must do, may do and must not do. |
| Artifact | One exact implementation. |
| Scope | The set of cases an agreement talks about, and the set of outcomes it can allow. |
| Case | One input of a function. For an event handler, one row (section 9). |
| Outcome | What an artifact gives for a case (section 6). |
| Clause | One named requirement of an agreement. |
| Open case | A case the requester has not decided. Calls on it are refused. |
| Covered case | A case that is in scope and not open. |
| Table | A complete list of results, written out entry by entry. |

## 1. Values

A value is one of these:

- null;
- true or false;
- a whole number from -9007199254740991 to 9007199254740991, which is -(2^53 - 1) to 2^53 - 1;
- a string: a sequence of Unicode code points, none of them a surrogate (U+D800 to U+DFFF);
- a list: zero or more values in order;
- a record: zero or more fields. A field has a key, which is a string, and a value. No two fields of one record have the same key. The fields have no order.

There are no numbers with a fraction. Amounts are written in whole units, such as cents.

Two values are equal when their canonical texts (section 2) are the same bytes. So 1 and true are different values, and true and false are not whole numbers.

A task value is a value in which every string and every record key uses only printable ASCII, the code points U+0020 to U+007E. Scope descriptions hold only task values.

## 2. Canonical text and hashes

The canonical text of a value is a sequence of bytes.

| Value | Canonical text |
| --- | --- |
| null | `null` |
| true, false | `true`, `false` |
| Whole number | Decimal digits with no leading zero, and a minus sign in front of a negative number. Zero is `0`. |
| String | A double quote, the characters as in the next table, a double quote. |
| List | `[`, the canonical texts of the items with `,` between them, `]`. |
| Record | `{`, the fields with `,` between them, `}`. A field is the canonical text of its key, then `:`, then the canonical text of its value. The fields are in ascending order of their keys. |

Characters inside a string:

| Code point | Written as |
| --- | --- |
| U+0022, the double quote | `\"` |
| U+005C, the backslash | `\\` |
| U+0008 | `\b` |
| U+0009 | `\t` |
| U+000A | `\n` |
| U+000C | `\f` |
| U+000D | `\r` |
| Any other code point below U+0020 | `\u00` and two lowercase hex digits, such as `\u001f` |
| Every other code point, U+007F included | Its UTF-8 bytes |

Key order. Two keys are compared code point by code point from the left. The first difference decides. A key that is the start of a longer key comes first. This is the same order as comparing the UTF-8 bytes of the keys. It is not the order of UTF-16 code units.

The canonical text has no white space outside strings, and nothing follows its last byte. Inside a string every code point is kept as it is: a space stays a space, and nothing is normalized.

A hash is the SHA-256 of a canonical text. It is written as 64 lowercase hex digits.

## 3. The strict decoder

One decoder reads every document that comes from outside. It takes bytes, and it gives a value or a rejection. It rejects the input when any of these rules is broken.

| Rule | The input is rejected when |
| --- | --- |
| D1 | it has more bytes than the byte limit |
| D2 | it is not valid UTF-8. Overlong forms, encoded surrogates and code points above U+10FFFF are not valid |
| D3 | it starts with a byte-order mark, the bytes EF BB BF |
| D4 | it is not one JSON value by the grammar of RFC 8259. Examples: empty input, a missing or extra comma, single quotes, a comment, `NaN`, a code point below U+0020 inside a string, an escape that JSON does not define |
| D5 | a number is not `0` and does not have this form: an optional minus sign, one digit from 1 to 9, then zero or more digits. So a fraction, an exponent and `-0` are rejected |
| D6 | a number is outside the range of section 1 |
| D7 | a `\u` escape gives a surrogate that is not part of a pair. A high surrogate (D800 to DBFF) must be followed at once by a `\u` escape of a low surrogate (DC00 to DFFF), and a low surrogate must follow a high one |
| D8 | a record has two fields with the same key. Keys are compared after their escapes are decoded, so `{"a":1,"\u0061":2}` is rejected |
| D9 | the nesting is deeper than the depth limit. A number, a string, true, false and null have depth 0. A list or a record has depth 1 plus the largest depth among its members, and depth 1 when it is empty |
| D10 | it holds more values than the element limit. Every number, string, true, false, null, list and record counts as one. A key does not count |
| D11 | anything other than white space follows the value |

White space is the space, the tab, the line feed and the carriage return. It may stand before the value, after it, and between tokens.

A high surrogate escape followed by a low surrogate escape gives one code point. Every other escape that JSON defines is accepted, also for a character that needs no escape.

When an input breaks several rules, the decoder may report any one of them.

Default limits: 67,108,864 bytes, depth 64, and 8,000,000 values. A limit of zero or less is an error. It never means "no limit".

## 4. Documents

A document is a record with a field `format` and a field `type`. In this revision `format` is the number 1. `type` is one of the type names in this document.

To read a document, decode it with the strict decoder. Then apply the rules below, and the rules given with its type.

| Rule | The document is rejected when |
| --- | --- |
| S1 | the value is not a record |
| S2 | `format` is missing or is not the number 1 |
| S3 | `type` is missing, is not a string, or is not the type that the reader expects |
| S4 | a field is present that the type does not define |
| S5 | a field that the type defines is missing. No field is optional |
| S6 | a field holds the wrong kind of value, or a value outside the range its type gives |

S4, S5 and S6 apply to every record whose fields this document defines: the document itself, and the records inside it, such as a clause, an outcome or a scope description.

Kinds of field:

- A hash is a string of exactly 64 characters, each one of `0` to `9` or `a` to `f`.
- Bits are a string in which every character is `0` or `1`. Position 0 is the first character.
- A name is a string of 1 to 64 printable ASCII characters that neither starts nor ends with a space.
- A count, an index and a number of a case, row or state are whole numbers of 0 or more.

A document refers to another document by the hash of the other one's canonical text. A document in a file may hold white space, and its fields may be in any order. Its hash is always the hash of its canonical text.

## 5. Scope descriptions

A scope description is a record. It describes a finite set of task values and puts them in one fixed order, the listing order. The position of a value in that order, counted from 0, is its index.

Every description has the field `form` and the fields of its form, and no others.

| `form` | Other fields | The set | Listing order |
| --- | --- | --- | --- |
| `values` | `values`: a list of 1 or more task values, all different | The listed values | As written |
| `bool` | None | false and true | false, then true |
| `int` | `min`, `max`: whole numbers with `min` at most `max` | The whole numbers from `min` to `max` | Ascending |
| `string` | `alphabet`: a string of 1 to 95 printable ASCII characters, all different. `min_len`, `max_len`: counts with `min_len` at most `max_len` | The strings made of characters of the alphabet, with a length from `min_len` to `max_len` | Shorter strings first. For the same length, compare character by character from the left, by position in `alphabet` |
| `list` | `item`: a scope description. `min_len`, `max_len` as for `string` | The lists of values from `item`, with a length from `min_len` to `max_len` | Shorter lists first. For the same length, compare item by item from the left, by index in `item` |
| `tuple` | `items`: a list of 1 or more scope descriptions | The lists with exactly one value from each description, in that order | Compare item by item from the left, by index in its description |
| `record` | `fields`: a record with 1 or more fields. Every key is a name, and every value is a scope description | The records with exactly these keys, each value from its description | Take the keys in ascending order (section 2). Compare value by value in that order, by index in its description |

Count. The number of values in a description `d`:

- `values`: the number of listed values. `bool`: 2. `int`: `max - min + 1`.
- `string`: with `k` characters in the alphabet, the sum of `k^n` for `n` from `min_len` to `max_len`.
- `list`: the same sum, with `k` the count of `item`.
- `tuple`: the product of the counts of its items. `record`: the product of the counts of its fields.

A count can be far larger than any limit. An implementation must not let it overflow. It may stop counting as soon as the count passes the limit it is checking.

Index. For a value `v` of the set:

- `values`: the position of the equal value in the list.
- `bool`: 0 for false, 1 for true.
- `int`: `v - min`.
- `string`, for a string of length `n`: the sum of `k^m` for `m` from `min_len` to `n - 1`, plus `r`. Start with `r = 0`. For each character from the left, `r = r * k + p`, where `p` is the position of the character in the alphabet.
- `list`, for a list of length `n`: the same, with `k` the count of `item`, and `p` the index of each item in `item`.
- `tuple`: start with `r = 0`. For each item from the left, `r = r * c + p`, where `c` is the count of its description and `p` is the index of the item in it.
- `record`: the same as `tuple`, over the keys in ascending order.

A value is in the set exactly when its index is defined: it is the right kind of value, it has the right length or the right keys, and every part is in its own set. The values true and 1 are different, so a `values` description may list both.

Size. The size of a value is the number of bytes of its canonical text. The largest size in a description is the largest size among the values of its set. It is found without listing them:

- `values`: the largest size among the listed values.
- `bool`: 5.
- `int`: the larger of the sizes of `min` and `max`.
- `string`: `2 + max_len * c`, where `c` is 2 when the alphabet holds a double quote or a backslash, and 1 otherwise.
- `list`: 2 when `max_len` is 0. Otherwise `2 + max_len * s + (max_len - 1)`, where `s` is the largest size in `item`.
- `tuple` with `k` items: 2, plus the largest size in each item, plus `k - 1`.
- `record` with `k` fields: 2, plus for each field the size of its key as a string, 1, and the largest size in its description, plus `k - 1`.

Like a count, a largest size can pass any limit. An implementation stops as soon as it passes the limit it is checking.

## 6. Outcomes

An outcome is what an artifact gives for one case. It has a kind.

| Kind | Meaning |
| --- | --- |
| value | The artifact returned a value. |
| error | The artifact stopped on purpose, through the one call that the gate provides for this. Nothing else about the stop is kept. |
| fault | The artifact stopped on an error it did not signal, or it returned something that is not a value. |
| limit | The artifact hit the step limit, or its result was over the size limit. |

An agreement can allow a value or an error. It can never allow a fault or a limit.

"No result" is not an outcome. It means that the machine failed while the artifact ran. It never appears in a table and never counts as a pass.

In a document, the outcome of a function is one of these records:

```
{"kind":"value","value":V}     {"kind":"error"}     {"kind":"fault"}     {"kind":"limit"}
```

`V` is any value whose size is at most the value size limit, 65,536 bytes by default. `V` does not have to be a task value, and it does not have to be in the scope.

The value size limit applies to every value that stands for an input, an outcome value, an event, an output, a state or a situation. It does not apply to bits, to the records that make up a document, or to a document as a whole. Those are bounded by the limits of the decoder.

## 7. Function documents

### 7.1 Scope of a function

```
{"format":1,"type":"scope","kind":"function","inputs":D,"filter":F,"outcomes":D}
```

- `inputs` is a scope description. Its values in listing order are the base inputs.
- `filter` is null, or bits with exactly one bit for each base input. A 1 keeps the input. A filter has at least one 1 and at least one 0. When every base input is kept, `filter` is null.
- `outcomes` is a scope description, the outcome scope.

The cases are the kept base inputs, in listing order, numbered from 0. Below, `N` is the number of cases and `M` is the count of the outcome scope.

Size rules, tested in this order:

1. The count of `inputs` is at most the case limit.
2. The largest size in `inputs` and the largest size in `outcomes` are each at most the value size limit. This is tested on the descriptions, so a filter cannot remove an input that is too large.
3. `N * M` is at most the pair limit.

### 7.2 Tables of a function agreement

```
{"format":1,"type":"function-tables","scope":H,"clauses":[C, ...]}
```

A clause `C` is one of these:

```
{"name":NAME,"about":"value","rows":[BITS, ...]}
{"name":NAME,"about":"error","cases":BITS}
```

- In a value clause, `rows[i][j]` is 1 when the clause allows, for case `i`, the value with index `j` in the outcome scope.
- In an error clause, `cases[i]` is 1 when the clause allows an error for case `i`.
- `gives an outcome` is the name of the built-in clause, which every agreement has and no table stores.

The document is well formed exactly when all of these hold:

1. `scope` is the hash of the scope document.
2. Every clause has one of the two shapes. The list of clauses may be empty.
3. Every `name` is a name (section 4). The names are all different, and none is `gives an outcome`.
4. Every value clause has exactly `N` rows, and each row has exactly `M` bits.
5. Every error clause has exactly `N` bits.

This document sets no limit on the number of clauses. The limits of the decoder bound the document.

The allowed outcomes of case `i`:

- The value with index `j` is allowed when every value clause has a 1 at `rows[i][j]`.
- An error is allowed when the tables hold at least one error clause and every error clause has a 1 at `cases[i]`.
- Nothing else is allowed.

So a value clause says nothing about errors, and an error clause says nothing about values. When the tables hold no error clause, an error is never allowed. When they hold no value clause, every value of the outcome scope is allowed.

### 7.3 Coverage

```
{"format":1,"type":"coverage","tables":H,"open":BITS}
```

A 1 in `open` marks an open case. A case with a 0 is covered.

The document is well formed exactly when `tables` is the hash of the tables document and `open` has exactly one bit for each case.

### 7.4 Artifact table of a function

```
{"format":1,"type":"function-artifact-table","scope":H,"outcomes":[O, ...]}
```

`outcomes` holds one outcome for each case, in case order.

The document is well formed exactly when `scope` is the hash of the scope document, `outcomes` has exactly `N` entries, and every entry is an outcome record of section 6 whose value, if it has one, is within the value size limit. The entry of an open case is tested like every other entry.

## 8. The function check

The check takes a scope, tables, a coverage and an artifact table that fit together: every hash reference matches and every length is right.

For each covered case `i`, in case order, the outcome of the artifact breaks clauses as follows:

| Outcome | Breaks |
| --- | --- |
| A value that is not in the outcome scope | The built-in clause |
| A value with index `j` | Every value clause with a 0 at `rows[i][j]` |
| An error, when the tables hold no error clause | The built-in clause |
| An error, when the tables hold an error clause | Every error clause with a 0 at `cases[i]` |
| A fault or a limit | The built-in clause |

The result:

- If no case is covered, the verdict is `nothing-covered`.
- Otherwise each clause gets a status, the built-in clause first and then the clauses of the tables in their order. A clause is established when no covered case breaks it. Otherwise it is refuted, with `first`, the smallest number of a covered case that breaks it, and `count`, the number of covered cases that break it.
- The verdict is `accepted` when every clause is established, and `rejected` otherwise.

Each status is about one clause alone. A value clause can be established while a covered case gives an error, a fault or a limit. A fault or a limit breaks the built-in clause. An error breaks the built-in clause when the tables hold no error clause. Otherwise it breaks each error clause that forbids it. An error that every error clause allows breaks no clause.

Open cases are never looked at.

## 9. Handler documents

A handler receives events one at a time and gives one output for each event. A history is the list of pairs of event and output so far, in order.

### 9.1 Scope of a handler

```
{"format":1,"type":"scope","kind":"handler","events":D,"outputs":D,"monitor":{"states":[V, ...],"steps":[E, ...]}}
```

- `events` and `outputs` are scope descriptions. Below, `K` is the count of `events` and `M` is the count of `outputs`.
- `monitor` is the scope monitor: a state machine that follows the history and says which events can arrive next.
- `states` holds the states of the monitor as values. State 0 is the start.
- `steps` has one entry for each state, and an entry has one item for each event index. An item is null when that event cannot arrive in that state. Such an event is unexpected. Otherwise the item is a list of state numbers: item `j` is the monitor state after the event was answered with output `j`.

The document is well formed exactly when all of these hold:

1. `events` and `outputs` are scope descriptions (section 5).
2. `states` holds 1 or more values, all different, each within the value size limit.
3. `steps` has exactly one entry for each state, and each entry has exactly `K` items.
4. Every item is null, or a list of exactly `M` state numbers, each below the number of states.

Any numbering of the states is accepted, as long as state 0 is the start. A state that no history reaches is accepted.

Size rules, tested in this order:

1. `K` and `M` are each at most the case limit.
2. The largest size in `events` and the largest size in `outputs` are each at most the value size limit.
3. The number of states is at most the monitor state limit.
4. The number of items of `steps` that are not null, times `M`, is at most the pair limit.

### 9.2 Tables of a handler agreement

```
{"format":1,"type":"handler-tables","scope":H,"clauses":[NAME, ...],"states":[{"scope":S,"situation":V}, ...],"rows":[R, ...]}
```

- `clauses` holds the clause names.
- `states` holds the monitor states of the agreement. A monitor state is a pair: the number `S` of a state of the scope monitor, and a situation `V`. The situation is what the agreement itself remembers of the history. State 0 is the start.
- `rows` has one entry for each state. The entry of state `i` is a list with one row for each event that is expected in scope state `states[i].scope`, in event order.

A row is:

```
{"allowed":[BITS, ...],"next":[T, ...]}
```

- `allowed` has one entry for each clause, in clause order. Bit `j` of an entry is 1 when that clause allows output `j` at this row.
- An output is allowed at a row when every clause has a 1 for it. With no clauses, every output is allowed.
- `next[j]` is the number of the monitor state after output `j`.

Rows are numbered from 0 in the order they appear: by state, then by event. The rows are the cases of a handler agreement.

A handler agreement cannot allow an error. An error step always breaks the built-in clause (section 10).

The document is well formed exactly when all of these hold:

1. `scope` is the hash of the scope document.
2. `clauses` holds names (section 4), all different, none of them `gives an outcome`. The list may be empty.
3. `states` holds 1 or more records `{"scope":S,"situation":V}`. `S` is the number of a state of the scope monitor. `V` is a value within the value size limit. All pairs are different. The `scope` of state 0 is 0.
4. `rows` has exactly one entry for each state. The entry of state `i` has exactly one row for each event that is expected in scope state `states[i].scope`.
5. In every row, `allowed` has exactly one entry for each clause, each entry has exactly `M` bits, and `next` has exactly `M` entries.
6. In every row, `next[j]` is null exactly when output `j` is not allowed. Otherwise it is the number of a state of this document, and for the row of state `i` and event `k`, `states[next[j]].scope` equals `steps[states[i].scope][k][j]` of the scope monitor.
7. The number of rows is at most the case limit, and the number of rows times `M` is at most the pair limit.

Any numbering of the states is accepted, as long as state 0 is the start. A state that no history reaches is accepted, and its rows are tested like all others. This document sets no limit on the number of clauses.

### 9.3 Coverage of a handler agreement

The coverage document of section 7.3, with exactly one bit for each row.

### 9.4 Artifact table of a handler

```
{"format":1,"type":"handler-artifact-table","scope":H,"states":[V, ...],"rows":[E, ...]}
```

- `states` holds the states of the artifact as values. State 0 is the initial state.
- `rows` has one entry for each state, and an entry has one item for each event index. An item is null, which means the table has no step for that state and event, or it is a step:

```
{"kind":"value","output":V,"next":A}     {"kind":"error"}     {"kind":"fault"}     {"kind":"limit"}
```

`V` is the output. `A` is the number of the artifact state after the step.

The document is well formed exactly when all of these hold:

1. `scope` is the hash of the scope document.
2. `states` holds 1 or more values, all different, each within the value size limit.
3. `rows` has exactly one entry for each state, and each entry has exactly `K` items.
4. Every item is null or a step of one of the four shapes. In a step of kind value, the output is a value within the value size limit, and `next` is the number of a state of this document.

Every item is tested, also an item that no walk needs. Any numbering of the states is accepted, as long as state 0 is the initial state. A state that no walk reaches is accepted, and so is a null item that no walk needs. The number of states has no limit of its own. The limits of the decoder bound the document.

## 10. The handler check

The check takes a scope, tables, a coverage and an artifact table that fit together.

A combination is a pair `(m, a)` of a monitor state number and an artifact state number.

1. If no row of monitor state 0 is covered, the verdict is `nothing-covered`. This includes a start state with no expected event.
2. Start with a list that holds one combination, `(0, 0)`. Take the combinations from the list in the order in which they were added.
3. For the combination `(m, a)`, go through the events that are expected in monitor state `m`, in event order. For event `k`:
   1. If the row of `m` and `k` is open, go to the next event.
   2. Look up the item `rows[a][k]` of the artifact table. If it is null, the verdict is `malformed` and the check stops.
   3. The step breaks clauses as in the table below.
   4. If the step breaks no clause, let `t` be `next[j]` of the row and `b` the `next` of the step. If `(t, b)` is already in the list, nothing more happens. If it is not, and the list already holds as many combinations as the combination limit, 200,000 by default, the verdict is `incomplete` and the check stops. Otherwise `(t, b)` is added at the end of the list, and the check remembers that it was reached from `(m, a)` by event `k` and output `j`.
   5. If the step breaks clauses, add 1 to the count of each broken clause. For a clause that is broken for the first time, store the history of `(m, a)`, the event `k`, and the outcome of the step.
4. When every combination in the list has been taken, the check ends. If no clause was broken, the verdict is `accepted` and every clause is established. Otherwise the verdict is `rejected`. Each broken clause is refuted, with what was stored for it and its count. Every other clause is open, because nothing is defined after a break.

| Step of the artifact | Breaks |
| --- | --- |
| An error, a fault or a limit | The built-in clause |
| A value with an output that is not in the output scope | The built-in clause |
| A value with an output of index `j` | Every clause with a 0 for output `j` at this row |

The history of `(0, 0)` is empty. The history of any other combination is the history of the combination it was reached from, followed by the pair `[k, j]` that was remembered for it.

Because combinations are taken in the order in which they were added, no shorter history leads to a break of a refuted clause than the one stored for it. When two breaks of one clause have histories of the same length, the stored one is the one the walk meets first.

The check looks only at the steps that the walk needs. A null item that the walk never needs changes nothing. When the walk would have to add a new combination beyond the limit before it meets a missing step, the verdict is `incomplete`.

An accepted verdict means this: in every session, of any length, in which every event was expected and no row was open, every output of the artifact was allowed.

## 11. Verdict lines and the judge command

Both programs offer the same command. It reads no store.

```
judge --scope FILE --tables FILE --coverage FILE
```

It reads the three documents. Then it reads artifact tables from standard input, one on each line, and writes one verdict for each line to standard output. A verdict is a canonical text followed by a line feed.

### 11.1 The command line

The arguments come in pairs: the name of an option, then its value. The pairs may come in any order. The form `--name=value` is not accepted. The three file options are required. The options of this table may be given too:

| Option | Default | What it limits |
| --- | --- | --- |
| `--max-bytes` | 67108864 | The bytes of each file and of each line |
| `--max-depth` | 64 | The depth of each document |
| `--max-elements` | 8000000 | The values in each document |
| `--max-value-bytes` | 65536 | The size of one value (section 6) |
| `--max-cases` | 100000 | The case limit |
| `--max-pairs` | 5000000 | The pair limit |
| `--max-monitor-states` | 1000 | The states of a scope monitor |
| `--max-combinations` | 200000 | The combinations of one handler check |

The value of a limit is a whole number of at least 1, written in decimal digits with no sign and no leading zero. A limit is at most 9007199254740991, the largest whole number of section 1. The depth limit is at most 10000. A larger value is a wrong command line. Every limit is inclusive: a quantity that equals its limit is accepted.

The command line is wrong when a required option is missing, an option is given twice, a name is not in this section, a name has no value, or the value of a limit is not as stated. Then the command writes this one line and ends with exit status 2. It reads no file.

```
{"problem":"usage"}
```

### 11.2 The three documents

The command reads the scope first, then the tables, then the coverage. A document is unusable when its file cannot be read, when it breaks a rule of section 3 or 4, when it is not well formed by section 7 or 9, when it passes a size rule, or when it does not fit the documents before it: tables of the other kind, or a hash that does not match. For the first unusable document the command writes one line and ends with exit status 2. It reads nothing from standard input.

```
{"document":"scope","problem":"unusable"}
```

with `scope`, `tables` or `coverage` as the document.

### 11.3 The lines

Standard input is a sequence of lines. A line ends at a line feed, the byte 0A. The line feed is not part of the line and does not count toward the byte limit. A carriage return is part of the line. If the input does not end with a line feed, its last bytes are a last line. If it does, nothing follows the last line. An input of no bytes has no line. Two line feeds in a row have an empty line between them.

For each line, in order, the command writes one verdict:

1. A line with more bytes than the byte limit is `malformed`. The command drops it up to its line feed without decoding it, and goes on with the next line.
2. A line that the strict decoder rejects is `malformed`. An empty line is rejected.
3. A line that is not an artifact table of the kind that fits the scope, or that is not well formed by section 7.4 or 9.4, is `malformed`.
4. Otherwise the check of section 8 or 10 runs and gives the verdict.

Before waiting for more standard input, the command has written to standard output one verdict, in order, for every line whose line feed it has read. At end of input, any nonempty final line without a line feed also receives one verdict. Several verdicts may be written together. So a caller may send one line, wait for its verdict, and then send the next.

### 11.4 How the command ends

| Exit status | When |
| --- | --- |
| 0 | The three documents were usable and every line got a verdict. The verdicts may be of any kind |
| 2 | A wrong command line, or an unusable document |
| 4 | Standard input could not be read to its end, or standard output could not be written. The verdicts written so far stand, and nothing more is written |
| 5 | A fault inside the program |

Standard error carries explanations for people. Its content is not fixed, and nothing depends on it.

A process that was ended by a signal has no exit status of this section, and it gives no assurance that it read its input to the end. Each verdict line that is complete, with its line feed, stands for its input line. A line without its line feed is dropped. A caller that needs every verdict needs exit status 0 and one verdict for each input line.

### 11.5 Verdicts

Verdicts of a function check:

```
{"clauses":[CLAUSE, ...],"covered":COUNT,"table":H,"verdict":"accepted"}
{"clauses":[CLAUSE, ...],"covered":COUNT,"table":H,"verdict":"rejected"}
{"covered":0,"table":H,"verdict":"nothing-covered"}
{"verdict":"malformed"}
```

with `CLAUSE` one of

```
{"name":NAME,"status":"established"}
{"count":COUNT,"first":CASE,"name":NAME,"status":"refuted"}
```

Verdicts of a handler check:

```
{"clauses":[CLAUSE, ...],"combinations":COUNT,"table":H,"verdict":"accepted"}
{"clauses":[CLAUSE, ...],"combinations":COUNT,"table":H,"verdict":"rejected"}
{"combinations":0,"table":H,"verdict":"nothing-covered"}
{"table":H,"verdict":"incomplete"}
{"verdict":"malformed"}
```

with `CLAUSE` one of

```
{"name":NAME,"status":"established"}
{"name":NAME,"status":"open"}
{"count":COUNT,"event":K,"history":[[K, J], ...],"name":NAME,"outcome":O,"status":"refuted"}
```

- `table` is the hash of the canonical text of the artifact table on that line.
- `covered` is the number of covered cases. `combinations` is the number of combinations in the list when the check ended.
- `history` holds pairs of an event index and an output index. `event` is the index of the event of the breaking step.
- `O` is the outcome of the breaking step without its `next`: `{"kind":"value","output":V}`, `{"kind":"error"}`, `{"kind":"fault"}` or `{"kind":"limit"}`.
- The first clause is always the built-in clause, with the name `gives an outcome`.

## 12. Sample stream

A sample stream turns a seed into numbers. The same seed and label give the same numbers in every implementation.

- A seed is 32 bytes. In text it is 64 lowercase hex digits.
- A label is 1 to 200 printable ASCII characters. It names what the stream is used for.
- Block `k` of a stream, for `k` = 0, 1, 2 and so on, is the SHA-256 of these bytes in this order: the 17 ASCII bytes of `reliance/sample/1`, one zero byte, the 32 bytes of the seed, the bytes of the label, one zero byte, and `k` as 8 bytes with the most significant byte first.
- The stream is block 0, then block 1, and so on. Bytes are taken from it in order. No byte is skipped and none is used twice.

`uniform(n)`, for `n` from 1 to 2^53, gives a whole number from 0 to `n - 1`, each with the same chance:

1. If `n` is 1, give 0. No byte is taken.
2. Let `b` be the number of bits needed to write `n - 1` in binary, and `c` the smallest number of bytes that holds `b` bits.
3. Take `c` bytes. Read them as one number, most significant byte first, and keep its lowest `b` bits.
4. If the result is below `n`, give it. Otherwise go back to step 3.

`weighted(w)`, for a list `w` of whole numbers that are each at least 1 and that sum to at most 2^53, gives a position in the list, each with a chance in proportion to its weight: let `r` be `uniform` of the sum of the weights, and give the smallest position `j` for which the sum of the weights up to and including `j` is above `r`.

An argument outside the stated range is an error: `n` below 1 or above 2^53, an empty list of weights, a weight below 1, or a sum above 2^53. On an error no byte is taken.

`n` and the weights are arguments of these two functions. They are not values of section 1: 2^53 is one more than the largest whole number that a document can hold.

A stream has 2^64 blocks. A program stops with an error before the block number would start again at 0.

The numbers are exactly uniform only if the bytes of the stream are independent and uniform. Bytes that come from a hash of a random seed are not exactly so. This document only fixes the numbers. A revision that builds a statistical claim on a stream must state that assumption next to the claim.

A later revision builds the samplers for large scopes on these two functions.

## 13. Worked examples

An implementation must reproduce every value in this section.

### 13.1 Canonical text and hashes

| Value | Canonical text | SHA-256 |
| --- | --- | --- |
| Zero | `0` | `5feceb66ffc86f38d952786c6d696c79c2dbc239dd4e91b46729d73a27fb57e9` |
| Minus one | `-1` | `1bad6b8cf97131fceab8543e81f7757195fbb1d36b376ee994ad1cf17699c464` |
| The largest whole number | `9007199254740991` | `f40b423c2dd95ff2b2f027e22208f438cf7242862e5e746860e697308c9add26` |
| The empty string | `""` | `12ae32cb1ec02d01eda3581b127c1fee3b0dc53572ed6baf239721a03d82e126` |
| The empty list | `[]` | `4f53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945` |
| The empty record | `{}` | `44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a` |
| A list of two strings | `["A","B"]` | `b64e3448a83a5b86466465080361c1a7e1157a27ddccd4b68069cb18caffb74a` |
| A record with a null | `{"k":null}` | `1593875d9ce96c358d8bc6a80b95e4fa420e006fae36a5e510d1ebf07a1a55aa` |

Escapes. The string of the seven code points U+0008, U+0009, U+000A, U+000C, U+000D, U+001F and U+007F has a canonical text of 19 bytes. In hex they are `225c625c745c6e5c665c725c75303031667f22`. Its SHA-256 is `43535f57240e8d547dd031f62ab92972f61e6b893f6b096adaeff175fe6f210e`.

Key order. A record has five fields: key `B` with value 4, key `a` with value 2, key `aa` with value 3, a key of the one code point U+FF5E with value 1, and a key of the one code point U+1F600 with value 0. In its canonical text the keys come in this order: `B`, `a`, `aa`, U+FF5E, U+1F600. The text has 37 bytes, and its SHA-256 is `865c4cfb0431ecf1276e6a336d94fcdb15219a1eacb285485bba1275795f39f3`. In UTF-16 order the last two keys would be the other way round.

A mixed record. The record with the fields `b` = the list of 1, -2, true and null; `a` = the string of `x`, U+000A and `y`; a key of the one code point U+00E9 with the string of U+0001, a double quote and a backslash; the key U+FF5E with 1; and the key U+1F600 with 0. Its canonical text has 68 bytes. With the three keys beyond ASCII written here as names in angle brackets, it reads:

```
{"a":"x\ny","b":[1,-2,true,null],"<U+00E9>":"\u0001\"\\","<U+FF5E>":1,"<U+1F600>":0}
```

Its SHA-256 is `13540eb15e204c946388ed3d413d13b22fcc96caacda16d64af550c7ad2e5aa3`.

The strict decoder. Each input is the exact bytes shown, with the default limits unless one is named. An input in hex is shown that way because some of its bytes are not printable. For a rejected input the table names one rule that it breaks.

| Input | Result |
| --- | --- |
| `{"a":1,"\u0061":2}` | Rejected, D8 |
| `{"\u0061":1}` | Accepted. Canonical text `{"a":1}` |
| `{"b":1,"a":2}` | Accepted. Canonical text `{"a":2,"b":1}` |
| `{"x":{"k":1,"k":1}}` | Rejected, D8 |
| `"\ud83d\ude00"` and `"\uD83D\uDE00"` | Accepted. One code point, U+1F600. Canonical text in hex `22f09f988022` |
| `"\ud83d"`, `"\ude00\ud83d"` and `"\ud83dx"` | Rejected, D7 |
| `"\u0000"` | Accepted. Canonical text `"\u0000"` |
| `"\u001F"` | Accepted. Canonical text `"\u001f"` |
| `"\/"` | Accepted. Canonical text `"/"` |
| `"\x41"` and `'a'` | Rejected, D4 |
| Hex `227f22`, a string with the raw byte 7F | Accepted. Canonical text in hex `227f22` |
| Hex `221f22`, a string with the raw byte 1F | Rejected, D4 |
| Hex `22c0af22`, `22eda08022` and `22f490808022` | Rejected, D2 |
| Hex `22efbfbf22`, a string with the code point U+FFFF | Accepted. Canonical text in hex `22efbfbf22` |
| Hex `efbbbf31`, a byte-order mark and `1` | Rejected, D3 |
| `0` | Accepted |
| `-0`, `1.0`, `1e2` and `1E2` | Rejected, D5 |
| `01`, `+1` and `-` | Rejected, D4 |
| `9007199254740991` and `-9007199254740991` | Accepted |
| `9007199254740992` and `-9007199254740992` | Rejected, D6 |
| Hex `205b0931202c0d0a32205d200a`, the list of 1 and 2 with every kind of white space | Accepted. Canonical text `[1,2]` |
| Hex `5b312c325d0c`, the text `[1,2]` and a form feed | Rejected, D11 |
| `[1,2] x` and `1 2` | Rejected, D11 |
| No bytes, and one space | Rejected, D4 |
| `[1,]`, `[1 2]`, `{"a":1,}`, `{a:1}`, `NaN`, `tru` and `True` | Rejected, D4 |
| 64 times `[`, then 64 times `]` | Accepted |
| 65 times `[`, then 65 times `]` | Rejected, D9 |
| `[]` and `[1]` with a depth limit of 1 | Accepted |
| `[[]]` and `{"a":[]}` with a depth limit of 1 | Rejected, D9 |
| `[1,2,3]` and `{"a":[true,null]}` with an element limit of 4 | Accepted |
| `[1,2,3]` and `{"a":[true,null]}` with an element limit of 3 | Rejected, D10 |
| `[1,2,3]` with a byte limit of 7 | Accepted |
| `[1,2,3]` with a byte limit of 6 | Rejected, D1 |
| `[1,2,3]` and one space, with a byte limit of 7 | Rejected, D1 |

### 13.2 Scopes

Let `IDS` be `{"form":"values","values":["A","B","C"]}` and `LISTS` be `{"form":"list","item":IDS,"min_len":0,"max_len":4}`.

- `LISTS` has a count of 121. Its listing starts: `[]`, `["A"]`, `["B"]`, `["C"]`, `["A","A"]`, `["A","B"]`, `["A","C"]`, `["B","A"]`.
- Indexes in `LISTS`: `["B","A"]` is 7. `["A","B","A"]` is 16. `["C","C","C","C"]` is 120. `["D"]` and a list of five items are not in the set.
- `{"form":"string","alphabet":"ba","min_len":1,"max_len":3}` has a count of 14 and lists as: `b a bb ba ab aa bbb bba bab baa abb aba aab aaa`. The index of `ab` is 4, and of `aab` it is 12.
- `{"form":"record","fields":{"people":{"form":"int","min":1,"max":3},"cents":{"form":"int","min":0,"max":2},"tip":{"form":"bool"}}}` has a count of 18. Its keys in order are `cents`, `people`, `tip`. Its listing starts with `{"cents":0,"people":1,"tip":false}`, then `{"cents":0,"people":1,"tip":true}`, then `{"cents":0,"people":2,"tip":false}`. The index of `{"cents":1,"people":2,"tip":true}` is 9.
- `{"form":"tuple","items":[{"form":"int","min":-1,"max":1},IDS]}` has a count of 9 and lists as: `[-1,"A"] [-1,"B"] [-1,"C"] [0,"A"] [0,"B"] [0,"C"] [1,"A"] [1,"B"] [1,"C"]`. The index of `[0,"C"]` is 5.
- `{"form":"values","values":[true,1,"1"]}` has a count of 3. The index of true is 0, of the number 1 it is 1, and of the string `1` it is 2. false is not in the set.

Largest sizes:

| Description | Largest size |
| --- | --- |
| `LISTS` | 17, the size of a list of four IDs |
| The `string` description above | 5 |
| The `record` description above | 34 |
| The `tuple` description above | 8 |
| `{"form":"string","alphabet":"a\"","min_len":0,"max_len":3}`, whose alphabet holds a double quote | 8 |
| `{"form":"values","values":["ok"]}` | 4 |
| `{"form":"int","min":-100,"max":5}` | 4 |
| `{"form":"bool"}` | 5 |
| `{"form":"list","item":{"form":"bool"},"min_len":0,"max_len":0}`, whose only value is `[]` | 2 |
| `{"form":"list","item":{"form":"int","min":1,"max":2000},"min_len":0,"max_len":1000}` | 5,001 |

With a value size limit of 3, a scope with the inputs `{"form":"values","values":["ok"]}` is unusable. A limit of 4 accepts these inputs.

### 13.3 A function: remove duplicate IDs

The scope has `LISTS` as its inputs and as its outcome scope, and no filter. So `N` is 121, `M` is 121, and there are 14,641 pairs. Its canonical text is:

```
{"filter":null,"format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope"}
```

Scope hash: `6473ffcd362f0c0a609eff095fb2371c2bfb9a4901e86802d848f61a50da0a5a`.

Write `first(x)` for the list `x` with every repeat of an ID removed, so that each ID stays at its first place. The tables hold three value clauses, in this order. For an input `x` and an outcome `y`:

| Clause | Allows `y` for `x` when |
| --- | --- |
| `same IDs` | the set of IDs in `y` equals the set of IDs in `x` |
| `no duplicates` | no ID occurs twice in `y` |
| `first-seen order` | `y` equals `first(x)` |

- Tables hash: `6be432c08fa35fda376861355c9ff41f42eb0c913c338e4f7699cd5c08cb82ec`. The canonical text of the tables has 45,284 bytes.
- Row 5 of `same IDs`, the row of the input `["A","B"]`, has its first 1 bits at positions 5 and 7.
- Row 7 of `first-seen order`, the row of the input `["B","A"]`, has one 1 bit, at position 7.
- The coverage with no open case has the hash `8ff2f7185be8fcc18433b06c4abdc5860e429bb7f29b7b6a781cdae19fa28cb8`.

Artifact tables. Each one gives `first(x)` except as stated.

| Artifact | Table hash | Result |
| --- | --- | --- |
| Gives `first(x)` | `ef21d748df880e0b5a88876801299d36bb5267d53f1cf90c89ccb79f276da27e` | accepted, 121 covered |
| Gives the IDs of `x` sorted, without repeats | `77d9362958dfaf22b18194c6bbb84cb8ead4228b3ff5f587158302ff01cfb815` | `first-seen order` refuted: first 7, count 68 |
| Keeps each ID at its last place | `42af8a02d0e320cbe2defa01b2e8057d3b55960f6b75629fe41f9fc76ece430c` | `first-seen order` refuted: first 16, count 42 |
| Gives the empty list for every input | `8a639148c682a6d0648a471d666b344156f763660ea22014d4c7f38fb76ac9bf` | `same IDs` and `first-seen order` refuted: first 1, count 120 each |
| Error for the empty list | `f038d543e802e03f2325400bebb5734516f8b2226f2af637f5c1dca53724ec4e` | `gives an outcome` refuted: first 0, count 1 |
| Fault for a list of four equal IDs | `25811e6acd1bd0e8fcbf5ee1f6b349f8bd21550a148c146af0b2d5d1657884ef` | `gives an outcome` refuted: first 40, count 3 |
| Gives `["D"]` for the empty list | `3f6ea62f82afc420f04809398bf0355c7939536c4886fec0d2ac16ddecf02c79` | `gives an outcome` refuted: first 0, count 1 |

The full verdict line of the second artifact:

```
{"clauses":[{"name":"gives an outcome","status":"established"},{"name":"same IDs","status":"established"},{"name":"no duplicates","status":"established"},{"count":68,"first":7,"name":"first-seen order","status":"refuted"}],"covered":121,"table":"77d9362958dfaf22b18194c6bbb84cb8ead4228b3ff5f587158302ff01cfb815","verdict":"rejected"}
```

Other tables and coverages over the same scope:

- Tables with only the first two clauses have the hash `e330922f9c9cf4b2ff0c4b7a8753af627bf12855926e19d5c83d6be3573208c2`. Under them 108 cases have more than one allowed outcome, the largest allowed set has 6 values, and the sorted artifact is accepted.
- Replace the third clause by `sorted`, which allows `y` when `y` is the sorted list of the IDs of `x` without repeats. The allowed sets of these tables and of the first tables differ on 68 cases.
- Add to the first tables a fourth clause, `{"name":"error only for the empty list","about":"error","cases":BITS}`, with a 1 for case 0 only. The hash is `0aa797788d8a336f7e75cb09cd1f5b154c6a3b2fe01344a01165246d0dd23ea0`. Case 0 then allows two outcomes, the value `[]` and an error. Case 1 allows only the value `["A"]`. The artifact with an error for the empty list is accepted, with five established clauses.
- The coverage of the first tables with cases 0 to 7 open has the hash `a233c6d6fd75e6ca481124ca388acf5773e8cef46bed2673c98101629e7b6e0d`. Under it the sorted artifact gives: `first-seen order` refuted, first 10, count 67, with 113 covered.
- With every case open the verdict line is `{"covered":0,"table":"ef21d748df880e0b5a88876801299d36bb5267d53f1cf90c89ccb79f276da27e","verdict":"nothing-covered"}` for the first artifact.

### 13.4 A handler: alert on the second failure in a row

The scope: events `fail` and `pass`, outputs `alert` and `quiet`, and a scope monitor with one state in which every event is expected.

```
{"events":{"form":"values","values":["fail","pass"]},"format":1,"kind":"handler","monitor":{"states":[null],"steps":[[[0,0],[0,0]]]},"outputs":{"form":"values","values":["alert","quiet"]},"type":"scope"}
```

Scope hash: `312c6cefc9c2f42a31627cf623e5baba986172131a1310fb63cbf83e09df8f0c`.

The agreement has one clause. Its situation is the number of failures in a row so far, 0 or 1. The output must be `alert` exactly when the event is `fail` and the situation is 1. After a `pass`, and after an alert, the situation is 0. The tables:

```
{"clauses":["alert on the second failure"],"format":1,"rows":[[{"allowed":["01"],"next":[null,1]},{"allowed":["01"],"next":[null,0]}],[{"allowed":["10"],"next":[0,null]},{"allowed":["01"],"next":[null,0]}]],"scope":"312c6cefc9c2f42a31627cf623e5baba986172131a1310fb63cbf83e09df8f0c","states":[{"scope":0,"situation":0},{"scope":0,"situation":1}],"type":"handler-tables"}
```

Tables hash: `ec13a050580cd243130c19cd03827e4d68c682c00188948ebd0c32e6e776bbdc`. The rows have the numbers 0 (state 0, `fail`), 1 (state 0, `pass`), 2 (state 1, `fail`) and 3 (state 1, `pass`). The coverage with no open row, `"open":"0000"`, has the hash `019f84dd5a44826f44e9fce4cce6f9cff9875bf76a27787d05dcafcc9d8a41c6`.

Artifact tables. A step is written here as output and next state.

| Artifact | States and steps (`fail`, `pass`) | Table hash |
| --- | --- | --- |
| A, counts failures | States 0 and 1. State 0: quiet to 1, quiet to 0. State 1: alert to 0, quiet to 0 | `4e11c4f47462cc203a07a1579c92c2010bdb2aa7e9720905f57c5d69a82de713` |
| B, alerts on every failure | One state, the string `s`: alert to 0, quiet to 0 | `060a5d6c96f1f599aa03db9eab82855000ac90b924225e0b6dbb0a566dcca8ac` |
| C, alerts on the third failure | States 0, 1 and 2. State 0: quiet to 1, quiet to 0. State 1: quiet to 2, quiet to 0. State 2: alert to 0, quiet to 0 | `223783a2da471f2b44d4d36ec2dc6fdcf7b13bde02bae17f73306b6a9bda9196` |
| D, faults on the second failure | As A, with a fault for `fail` in state 1 | `e4b86f9bc4eef407ba70b1fa28566524eebfb8b89325bfeaf90ea03645cee5bc` |
| E, a step is missing | As A, with null for `fail` in state 1 | `b92cbd3fdc6008b00df517286cc2a381e7776b15cb9dad9b27b40de780c034b7` |
| F, an unknown output | One state, the number 0: the output `loud` to 0, quiet to 0 | `fa142ed1839583b5f808694bd967e1d59278d5b6c89b374d37711adfadcbc4ae` |

The states of A, D and E are the numbers 0 and 1 as values. The states of C are the numbers 0, 1 and 2. The canonical text of A:

```
{"format":1,"rows":[[{"kind":"value","next":1,"output":"quiet"},{"kind":"value","next":0,"output":"quiet"}],[{"kind":"value","next":0,"output":"alert"},{"kind":"value","next":0,"output":"quiet"}]],"scope":"312c6cefc9c2f42a31627cf623e5baba986172131a1310fb63cbf83e09df8f0c","states":[0,1],"type":"handler-artifact-table"}
```

Verdict lines with no open row:

```
A  {"clauses":[{"name":"gives an outcome","status":"established"},{"name":"alert on the second failure","status":"established"}],"combinations":2,"table":"4e11c4f47462cc203a07a1579c92c2010bdb2aa7e9720905f57c5d69a82de713","verdict":"accepted"}
B  {"clauses":[{"name":"gives an outcome","status":"open"},{"count":1,"event":0,"history":[],"name":"alert on the second failure","outcome":{"kind":"value","output":"alert"},"status":"refuted"}],"combinations":1,"table":"060a5d6c96f1f599aa03db9eab82855000ac90b924225e0b6dbb0a566dcca8ac","verdict":"rejected"}
C  {"clauses":[{"name":"gives an outcome","status":"open"},{"count":1,"event":0,"history":[[0,1]],"name":"alert on the second failure","outcome":{"kind":"value","output":"quiet"},"status":"refuted"}],"combinations":2,"table":"223783a2da471f2b44d4d36ec2dc6fdcf7b13bde02bae17f73306b6a9bda9196","verdict":"rejected"}
D  {"clauses":[{"count":1,"event":0,"history":[[0,1]],"name":"gives an outcome","outcome":{"kind":"fault"},"status":"refuted"},{"name":"alert on the second failure","status":"open"}],"combinations":2,"table":"e4b86f9bc4eef407ba70b1fa28566524eebfb8b89325bfeaf90ea03645cee5bc","verdict":"rejected"}
E  {"verdict":"malformed"}
F  {"clauses":[{"count":1,"event":0,"history":[],"name":"gives an outcome","outcome":{"kind":"value","output":"loud"},"status":"refuted"},{"name":"alert on the second failure","status":"open"}],"combinations":1,"table":"fa142ed1839583b5f808694bd967e1d59278d5b6c89b374d37711adfadcbc4ae","verdict":"rejected"}
```

Further results:

- With a combination limit of 1, artifact A gives `{"table":"4e11c4f47462cc203a07a1579c92c2010bdb2aa7e9720905f57c5d69a82de713","verdict":"incomplete"}`. With a combination limit of 2 it is accepted with 2 combinations, as with no limit.
- The coverage `"open":"0010"`, with row 2 open, has the hash `426cfdd2fa3ca7dc778b7f3f4def5c2ce5475f2f9300dbee90c25ee47481771f`. Under it artifact C is accepted with 2 combinations, because its only break was at the open row.
- With the coverage `"open":"1100"` every artifact that is well formed gives `nothing-covered` with 0 combinations.

Structure and ties. Four more artifact tables:

| Artifact | States and steps (`fail`, `pass`) | Table hash |
| --- | --- | --- |
| G, alerts on every event | One state, the string `g`: alert to 0, alert to 0 | `77cc07f00279c1beba0f827316963fea279ac729c903b7ed95b74f04e6f5e7fb` |
| H, a step names a state that does not exist | As A, but the alert step has `next` 5 | None. The table is not well formed |
| I, a state that is never reached | As A, with a third state, the number 2, that has null for both events | `219b6bd5b55ff3d069a457d0d7a7ed3cc83742fc480bda1f0e160f2ee24a0a69` |
| J, a missing step behind another state | As C, with null for `fail` in state 1 | `ce29a80de9c8daf8985f7a3998535f10631f8f0f7350984e3d1830c3758cd31c` |

The canonical text of H:

```
{"format":1,"rows":[[{"kind":"value","next":1,"output":"quiet"},{"kind":"value","next":0,"output":"quiet"}],[{"kind":"value","next":5,"output":"alert"},{"kind":"value","next":0,"output":"quiet"}]],"scope":"312c6cefc9c2f42a31627cf623e5baba986172131a1310fb63cbf83e09df8f0c","states":[0,1],"type":"handler-artifact-table"}
```

- G breaks the clause twice in the start state, once for each event. Both breaks have the empty history. The stored break is the one for event 0, because the walk meets it first:

```
{"clauses":[{"name":"gives an outcome","status":"open"},{"count":2,"event":0,"history":[],"name":"alert on the second failure","outcome":{"kind":"value","output":"alert"},"status":"refuted"}],"combinations":1,"table":"77cc07f00279c1beba0f827316963fea279ac729c903b7ed95b74f04e6f5e7fb","verdict":"rejected"}
```

- H is `malformed` under every coverage, also with every row open (`"open":"1111"`). Its structure is tested before the check starts. Artifact A with every row open gives `{"combinations":0,"table":"4e11c4f47462cc203a07a1579c92c2010bdb2aa7e9720905f57c5d69a82de713","verdict":"nothing-covered"}`.
- I is accepted with 2 combinations, like A. No walk needs the steps of its third state.
- J is `malformed` with no open row: the walk reaches state 1 and needs the missing step. With a combination limit of 1 the walk stops before that, and the verdict is `{"table":"ce29a80de9c8daf8985f7a3998535f10631f8f0f7350984e3d1830c3758cd31c","verdict":"incomplete"}`.

### 13.5 A handler with a scope monitor: the door light

Events `open` and `close`, outputs `light-on` and `light-off`. The scope monitor has the states `closed` and `open`. In `closed` only the event `open` is expected, and in `open` only the event `close`.

```
{"events":{"form":"values","values":["open","close"]},"format":1,"kind":"handler","monitor":{"states":["closed","open"],"steps":[[[1,1],null],[null,[0,0]]]},"outputs":{"form":"values","values":["light-on","light-off"]},"type":"scope"}
```

Scope hash: `a003ad02f252e292066140f772d963736fbc2ce720c9d0e1902a0838681fe071`.

The agreement has one clause and a situation that is always null. The output must be `light-on` for `open` and `light-off` for `close`.

```
{"clauses":["light follows the door"],"format":1,"rows":[[{"allowed":["10"],"next":[1,null]}],[{"allowed":["01"],"next":[null,0]}]],"scope":"a003ad02f252e292066140f772d963736fbc2ce720c9d0e1902a0838681fe071","states":[{"scope":0,"situation":null},{"scope":1,"situation":null}],"type":"handler-tables"}
```

Tables hash: `b9567932c67495b869efbc106f61889586b57f669787a50cd815a2b2f3fa4a8b`. There are two rows. The coverage `"open":"00"` has the hash `dabca05d9fbbb6fad8a3bff9cb59e6a8799a6db11fde6fc642c38bd114f58628`.

Two artifacts, each with the one state null and a step for both events:

| Artifact | Steps (`open`, `close`) | Table hash | Result |
| --- | --- | --- | --- |
| Follows the door | light-on to 0, light-off to 0 | `506841757620af17c29a789ae32a40f8f9d830e3a3a4336702ffa792f504195f` | accepted, 2 combinations |
| Light stays on | light-on to 0, light-on to 0 | `5c37b4b040414d5fff6602645a5325763d2f5e15a866fda4d74c54d49154bd07` | rejected, 2 combinations |

The verdict line of the second artifact:

```
{"clauses":[{"name":"gives an outcome","status":"open"},{"count":1,"event":1,"history":[[0,0]],"name":"light follows the door","outcome":{"kind":"value","output":"light-on"},"status":"refuted"}],"combinations":2,"table":"5c37b4b040414d5fff6602645a5325763d2f5e15a866fda4d74c54d49154bd07","verdict":"rejected"}
```

With the coverage `"open":"01"` the second artifact is accepted with 2 combinations.

### 13.6 Sample stream

The seed is the 32 bytes 00, 01, 02 and so on up to 1f.

- Label `test`, block 0: `9f14ce055df243c60f63dbff6e805ebe1fdcc29ae7e058170a7ec406d9939f97`.
- Label `test`, block 1: `241cec018328515d9d4e958bce39bc72809fc192e9e5fba8c1da23f516786c04`.

One stream with the label `test`, used for these calls in this order:

| Call | Result | Bytes taken so far |
| --- | --- | --- |
| `uniform(1)` | 0 | 0 |
| `uniform(2)` | 1 | 1 |
| `uniform(3)` | 0 | 2 |
| `uniform(6)` | 5 | 4 |
| `uniform(10)` | 2 | 6 |
| `uniform(256)` | 67 | 7 |
| `uniform(257)` | 15 | 9 |
| `uniform(1000)` | 987 | 11 |
| `uniform(9007199254740992)` | 8847221902417884 | 18 |

Each of the following starts a new stream:

- Label `test`, twenty calls of `uniform(6)`: 4 5 5 2 3 3 3 0 4 2 2 0 0 2 4 1 3 4 4 4. They take 35 bytes.
- Label `audit/1/0`, ten calls of `uniform(121)`: 38 63 118 42 17 59 11 111 76 20. They take 12 bytes.
- Label `test`, ten calls of `weighted` with the weights 1, 2 and 7: 2 2 1 2 2 2 0 1 2 0. They take 22 bytes.
- Label `test`: after 30 bytes are taken, the next 4 bytes are `9f97241c`.

### 13.7 Lines of the judge command: a function

A function that must give the opposite of a truth value. The three files hold these canonical texts, with no line feed at the end.

The scope has 111 bytes and the hash `33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0`:

```
{"filter":null,"format":1,"inputs":{"form":"bool"},"kind":"function","outcomes":{"form":"bool"},"type":"scope"}
```

The tables have 189 bytes and the hash `74728e57f1e72eb4920e016028bf5619b193432ea3ab86eff54882983e95c9be`:

```
{"clauses":[{"about":"value","name":"gives the opposite","rows":["01","10"]}],"format":1,"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0","type":"function-tables"}
```

The coverage has 118 bytes and the hash `cf9b3dfa4563d95266fa056875ca1148085a82f60089267f89f5545fd7a9d5fd`:

```
{"format":1,"open":"00","tables":"74728e57f1e72eb4920e016028bf5619b193432ea3ab86eff54882983e95c9be","type":"coverage"}
```

Two artifact tables: `P` gives the opposite and has 194 bytes, `Q` always gives true and has 193 bytes.

```
P  {"format":1,"outcomes":[{"kind":"value","value":true},{"kind":"value","value":false}],"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0","type":"function-artifact-table"}
Q  {"format":1,"outcomes":[{"kind":"value","value":true},{"kind":"value","value":true}],"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0","type":"function-artifact-table"}
```

`P2` is the table `P` written another way in 204 bytes: another field order, spaces, and one tab. Here the tab is shown as `<TAB>`:

```
{ "type" : "function-artifact-table",<TAB>"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0", "outcomes":[ {"value":true,"kind":"value"}, {"kind":"value","value":false} ], "format":1 }
```

The bytes of `P2` in hex:

```
7b20227479706522203a202266756e6374696f6e2d61727469666163742d7461626c65222c092273636f7065223a2233336165383835303435323363643935643934313237363361373238343630383530363366346532306138616432393166343432356437316463633962306330222c20226f7574636f6d6573223a5b207b2276616c7565223a747275652c226b696e64223a2276616c7565227d2c207b226b696e64223a2276616c7565222c2276616c7565223a66616c73657d205d2c2022666f726d6174223a31207d
```

The command runs with `--max-bytes 204`. Standard input holds thirteen lines. Each of the first twelve is followed by one line feed, and nothing follows the thirteenth.

| Line | Bytes of the line | Verdict |
| --- | --- | --- |
| 1 | `P` | accepted |
| 2 | `P`, then 10 spaces: 204 bytes | accepted |
| 3 | `P`, then 11 spaces: 205 bytes | `malformed` |
| 4 | `Q` | rejected |
| 5 | No bytes | `malformed` |
| 6 | `P`, then a carriage return | accepted |
| 7 | `P2` | accepted, with the table hash of `P` |
| 8 | `P` without its second outcome, as canonical text: 163 bytes | `malformed` |
| 9 | `P` with `{"kind":"limit"}` in place of its first outcome, as canonical text: 181 bytes | rejected |
| 10 | The coverage document | `malformed` |
| 11 | `P` with the scope hash of section 13.5 in place of its own, as canonical text | `malformed` |
| 12 | The one byte `{` | `malformed` |
| 13 | `Q` | rejected |

- The input has 2,057 bytes. Its SHA-256 is `badbc80e48fe0e11c1a7a231f6f5b157a44103a94013abf473b32d4e67d4c586`.
- The output has 1,774 bytes. Its SHA-256 is `d80f6a6d79e2b772557abde29e5de32d2e637c5bcc978fddee84ec84d1167c6a`. The exit status is 0.
- With one more line feed at the end of the input, the output is the same.

The lines 1, 2, 6 and 7 of the output:

```
{"clauses":[{"name":"gives an outcome","status":"established"},{"name":"gives the opposite","status":"established"}],"covered":2,"table":"5b4c1f59e9685eeb3068bc014969223a4ae314688dd26f3e0d33117fac141c94","verdict":"accepted"}
```

The lines 4 and 13:

```
{"clauses":[{"name":"gives an outcome","status":"established"},{"count":1,"first":1,"name":"gives the opposite","status":"refuted"}],"covered":2,"table":"83224afe3f4d1753123b50ce2c5b794f17ea21e8398afe3765081c62c475160f","verdict":"rejected"}
```

Line 9:

```
{"clauses":[{"count":1,"first":0,"name":"gives an outcome","status":"refuted"},{"name":"gives the opposite","status":"established"}],"covered":2,"table":"8fb4e2a1f3756a6b887ddcc26c657f4fffa17fccaabffc77b6fd50a8a484dde2","verdict":"rejected"}
```

Further results, each with the default limits unless one is named:

- With no input bytes the output has no bytes, and the exit status is 0. With an input of one line feed the output is the one line `{"verdict":"malformed"}`.
- With `--max-bytes 188` the tables file is over the limit. The output is the one line `{"document":"tables","problem":"unusable"}`, and the exit status is 2. With `--max-bytes 110` the line names `scope`.
- The table `P` with the string of 20 times `x` as its second value is rejected: `gives an outcome` is refuted, first 1, count 1, and the table hash is `77192f261a5dff2fcda8115b747ae892b65bb7f363aae0cac68c2105eed132f2`. That string has a size of 22. With `--max-value-bytes 22` the verdict is the same, and with `--max-value-bytes 21` the line is `malformed`.
- The largest size in the inputs and in the outcomes is 5, the size of false. With `--max-value-bytes 4` the scope is unusable.
- The coverage with both cases open has the hash `a7fcab403ac092121bc1b1d691376095de401989a9e14d978832990159e918dc`. Under it `P` gives `{"covered":0,"table":"5b4c1f59e9685eeb3068bc014969223a4ae314688dd26f3e0d33117fac141c94","verdict":"nothing-covered"}`, and line 8 is still `malformed`.
- The line for an unusable scope has 42 bytes with its line feed. In hex: `7b22646f63756d656e74223a2273636f7065222c2270726f626c656d223a22756e757361626c65227d0a`.
- The line for a wrong command line has 20 bytes with its line feed. In hex: `7b2270726f626c656d223a227573616765227d0a`.

### 13.8 Lines of the judge command: a handler

The three files hold the canonical texts of the door light documents of section 13.5, with no line feed at the end: the scope has 234 bytes, the tables have 300 bytes, and the coverage `"open":"00"` has 118 bytes. The command runs with `--max-bytes 300`, so the tables file is exactly at the limit.

Write `P` for the canonical text of the artifact that follows the door, 239 bytes, and `Q` for that of the artifact whose light stays on, 238 bytes:

```
P  {"format":1,"rows":[[{"kind":"value","next":0,"output":"light-on"},{"kind":"value","next":0,"output":"light-off"}]],"scope":"a003ad02f252e292066140f772d963736fbc2ce720c9d0e1902a0838681fe071","states":[null],"type":"handler-artifact-table"}
Q  {"format":1,"rows":[[{"kind":"value","next":0,"output":"light-on"},{"kind":"value","next":0,"output":"light-on"}]],"scope":"a003ad02f252e292066140f772d963736fbc2ce720c9d0e1902a0838681fe071","states":[null],"type":"handler-artifact-table"}
```

Standard input holds seven lines. Each of the first six is followed by one line feed, and nothing follows the seventh.

| Line | Bytes of the line | Verdict |
| --- | --- | --- |
| 1 | `P` | accepted |
| 2 | `P`, then 61 spaces: 300 bytes | accepted |
| 3 | `P`, then 62 spaces: 301 bytes | `malformed` |
| 4 | `Q` | rejected |
| 5 | No bytes | `malformed` |
| 6 | `P`, then a carriage return | accepted |
| 7 | `Q` | rejected |

- The input has 1,562 bytes. Its SHA-256 is `8f7c678ba5745055ce4ab60cd0dff1de22bb13e2fdc49107433dc5e42925f016`.
- The output has 1,371 bytes. Its SHA-256 is `c7f0d13ec54364ec56658df9569693586dd3aacd3171dd6604e38595aa2e6e9e`. The exit status is 0.
- The lines 1, 2 and 6 of the output are the same accepted verdict, with the table hash `506841757620af17c29a789ae32a40f8f9d830e3a3a4336702ffa792f504195f`. The lines 4 and 7 are the verdict line shown in section 13.5. The lines 3 and 5 are `{"verdict":"malformed"}`.
- With one more line feed at the end of the input, the output is the same.
- With no input bytes the output has no bytes, and the exit status is 0.
- With an input of one line feed the output is one line, `{"verdict":"malformed"}`.
- With `--max-bytes 299` the tables file is over the limit. The output is the one line `{"document":"tables","problem":"unusable"}`, and the exit status is 2. With `--max-bytes 233` the line names `scope`.

### 13.9 Limits on the command line, and a value too long to build

The values of a limit, with the files of section 13.7:

| Options | Result |
| --- | --- |
| `--max-cases 9007199254740991`, and the same value for each other limit apart from the depth limit | Accepted |
| `--max-cases 9007199254740992`, and `--max-cases 99999999999999999999` | The usage line, exit status 2 |
| `--max-depth 10000` | Accepted |
| `--max-depth 10001` | The usage line, exit status 2 |
| `--max-bytes 0`, `--max-cases 01`, and `--max-elements abc` | The usage line, exit status 2 |

A long value. The scope has one case: the string of 3,000,000,000 times `a`. Its count is 1 and its largest size is 3,000,000,002. A check never needs the string itself, so a program must not build it or loop over its length.

The scope, 170 bytes, hash `9ae8de9a9198d6634caff95a861c7480544553fa0a991009aa714b36b5a67c2e`:

```
{"filter":null,"format":1,"inputs":{"alphabet":"a","form":"string","max_len":3000000000,"min_len":3000000000},"kind":"function","outcomes":{"form":"bool"},"type":"scope"}
```

The tables, 176 bytes, hash `19b760f4dee9732c91d40e2b3c2cd410159f89a5e0756fdf3bad5c4c1a883510`:

```
{"clauses":[{"about":"value","name":"gives true","rows":["01"]}],"format":1,"scope":"9ae8de9a9198d6634caff95a861c7480544553fa0a991009aa714b36b5a67c2e","type":"function-tables"}
```

The coverage, 117 bytes, hash `a396bea3ec4970d51de21067237ccbafa5da6c6cc1d4ef9588f9df0f04d3ad16`:

```
{"format":1,"open":"0","tables":"19b760f4dee9732c91d40e2b3c2cd410159f89a5e0756fdf3bad5c4c1a883510","type":"coverage"}
```

Standard input, two lines, 329 bytes with the line feeds, SHA-256 `11453da60e0b41bb3a8b7f7b4df4d3f701c3d5af23b0145df3d1f4f2e6aa9b33`:

```
{"format":1,"outcomes":[{"kind":"value","value":true}],"scope":"9ae8de9a9198d6634caff95a861c7480544553fa0a991009aa714b36b5a67c2e","type":"function-artifact-table"}
{"format":1,"outcomes":[{"kind":"value","value":false}],"scope":"9ae8de9a9198d6634caff95a861c7480544553fa0a991009aa714b36b5a67c2e","type":"function-artifact-table"}
```

Standard output with the value size limit 4,000,000,000: two lines, 452 bytes with the line feeds, SHA-256 `523970716641dfaaa9a1dfa450ab9a3dd22b9a880773ccc498ad61daf9a1a6db`:

```
{"clauses":[{"name":"gives an outcome","status":"established"},{"name":"gives true","status":"established"}],"covered":1,"table":"30f202ab3b0912f103afd55a3f47d45f6ee91517e44078eb4aa888d6ef6e3c32","verdict":"accepted"}
{"clauses":[{"name":"gives an outcome","status":"established"},{"count":1,"first":0,"name":"gives true","status":"refuted"}],"covered":1,"table":"7d07639024b914e311210c1534110f417bc474777e577cf6f622f7055aae5077","verdict":"rejected"}
```

With the default limits the scope is unusable, because its largest size is over the value size limit:

```
{"document":"scope","problem":"unusable"}
```

## 14. Limits

| Limit | Default | What it bounds | When it is passed |
| --- | --- | --- | --- |
| Byte limit | 67,108,864 | The bytes of one input of the strict decoder: one file, or one line of standard input | A file is unusable. A line is `malformed` |
| Depth limit | 64 | The depth of one input of the strict decoder | The same |
| Element limit | 8,000,000 | The values in one input of the strict decoder | The same |
| Value size limit | 65,536 | The size of one input, outcome value, event, output, state or situation. For the values of a scope description it is tested on the description (section 5) | A scope or tables document is unusable. An artifact table is `malformed` |
| Case limit | 100,000 | The base inputs of a function. The events of a handler, and its outputs. The rows of handler tables | The document is unusable |
| Pair limit | 5,000,000 | `N * M` of a function scope. The items of `steps` that are not null, times `M`, in a scope monitor. The rows times `M` of handler tables | The document is unusable |
| Monitor state limit | 1,000 | The states of a scope monitor | The scope is unusable |
| Combination limit | 200,000 | The combinations of one handler check | The verdict is `incomplete` when one more is needed |

Every limit is a whole number from 1 to 9007199254740991, except the depth limit, which is a whole number from 1 to 10000. Every limit is inclusive. No setting means "no limit".

The limits are independent of each other. Tables within the case limit and the pair limit can still pass the byte limit, because a clause holds one character for each pair. Tables with `c` value clauses over `P` pairs have more than `c * P` bytes. So with the default limits, tables at the pair limit cannot hold more than 13 value clauses.

Nothing is ever cut short to fit a limit. A document over a limit is unusable as a whole. A handler check is `incomplete` when it would have to add a new combination beyond the limit. A check that needs exactly as many combinations as the limit allows is complete.

## 15. Left for later revisions

- Scopes that cannot be listed. A later revision adds descriptions for them, samplers and strata built on the sample stream of section 12, and the documents of tested calls and audits. If a document has to carry the bound 2^53 of section 12, that revision gives it an encoding.
- Allowed errors in a handler. In this revision an error step of a handler always breaks the built-in clause. A revision that lets a handler agreement allow an error must also say whether the session goes on after the error, and in which state.

The store of the gate, its commands other than `judge` and the documents it writes are described in `interface.md`. That document can change without a new revision of this one, as long as no byte of a document, hash or verdict defined here changes.

## 16. Revisions

Revision 1 is the first frozen text.

Revision 2 changes no byte of any document, hash or verdict, so the format number stays 1. It settles four points where the words of revision 1 allowed two readings:

1. Section 11.1 and section 14: a limit is at most 9007199254740991.
2. Section 11.1 and section 14: the depth limit is at most 10000.
3. Section 11.3: a verdict is written before the command waits for more input.
4. Section 11.4: what a caller has when the process was ended by a signal.

It adds the worked examples of section 13.9. In sections 12 and 15, "revision 2" became "a later revision", because large scopes are not part of this revision.
