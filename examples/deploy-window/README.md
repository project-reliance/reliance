# Deploy window example

The request: "Engineers can deploy from 9 to 5 on weekdays, unless there is a release freeze. Admins can deploy at any time."

The request can be read in four ways. Each reading is a candidate agreement. Two implementations are then checked against the agreement that the answers pick.

## The scope

The input is one record with four keys:

- `day`: "Mon" to "Sun";
- `freeze`: false or true, for a release freeze;
- `role`: "admin", "engineer" or "contractor";
- `time`: "00:00" to "23:30", in steps of 30 minutes.

That gives 2,016 cases. They are listed by the keys in ascending order: day, then freeze, then role, then time. The outcome is false (no deploy) or true (deploy).

No file here holds the scope document. The tests build it, and its hash is `3d4783dc1c1b3087b40b62fb6215a411476d3e69d983047d1b45cc4fabd3d1c3`.

## The files

| File | What it is |
| --- | --- |
| `scope.json` | The scope source of the scope above. It has no filter and so no module, and `scope build` builds it into the scope with that hash. |
| `r1.json`, `r1.star` | Reading 1: admins may deploy also during a freeze; engineers may deploy up to but not including 17:00. |
| `r2.json`, `r2.star` | Reading 2: a freeze stops admins too; engineers may deploy up to but not including 17:00. |
| `r3.json`, `r3.star` | Reading 3: admins may deploy also during a freeze; engineers may still deploy at 17:00. |
| `r4.json`, `r4.star` | Reading 4: a freeze stops admins too; engineers may still deploy at 17:00. |
| `a.star` | An implementation of reading 2, written plainly. |
| `b.star` | A shorter implementation that is wrong: after the freeze and the admin tests, it treats every other role as an engineer, so contractors may deploy in working hours. |
| `b-fixed.star` | `b.star` with the missing role check added: after the freeze and the admin tests, only an engineer may deploy in working hours. It is accepted. |

In every reading, engineers may deploy only Monday to Friday, only without a freeze, and from 09:00. Contractors may never deploy.

Each `rN.json` is an agreement source. It names the scope by its hash and its module by the SHA-256 of the bytes of `rN.star`. It has one value clause, `matches the reading`. Its predicate `matches_reading(x, y)` is true exactly when `y` is what the reading allows for the input `x`.

`a.star` and `b.star` each define `run(x)`, which gives true or false for the input `x`.

## What the example shows

- The four readings disagree on 341 cases.
- The first question is case 82 (an engineer, Monday, no freeze, 17:00). The answer "refused" leaves readings 1 and 2.
- The next question is case 144 (an admin, Monday, a freeze, 00:00). The answer "refused" leaves reading 2.
- Reading 2 allows a deploy in 416 cases and refuses it in 1,600.
- `a.star` is accepted.
- `b.star` is rejected: it breaks `matches the reading` in 80 cases, from case 114. Those are the contractor cases in working hours. It gives the right answer on cases 82 and 144, so the two questions alone do not find its fault.
