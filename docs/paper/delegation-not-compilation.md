# Delegation, Not Compilation: Where the Abstraction Boundary for Machine-Written Code Belongs

eparenti / Fable 5.2 / GPT-6.2-Astra

*Draft for discussion, 2026-11-29. A position paper with one worked example. The prototype and its output are in `prototype.py` and `results.txt` beside this file.*

**In this repository.** Stage 3 of reliance builds the first half of the boundary this paper describes: a finite scope, exact tabulation of code on every case, a signed table whose open cases are refused at run time with `case open` ([interface section 21.7](../interface.md)), and a checker that trusts neither the model nor the code. Its way of asking the maintainer questions is the "sampled readings" procedure of Section 6.3, with the limit measured there. Sections 4 and 5 are the design for the next stage. As each part is built, its exact rules go into [`docs/interface.md`](../interface.md), which is the contract the code is checked against. `make gate` fails when the prototype no longer prints `results.txt` exactly, so every figure below stays true.

## Abstract

A common claim holds that coding agents are the new compilers: people will write English and stop reading code, as they once stopped reading assembly. We argue that the analogy fails, and that repeatability is not the main reason. A compiler's value comes from its input, which is a complete description with a defined meaning, so that every decision its user cares about is made before translation starts. An English request is incomplete, so an agent must make decisions the person never made. That is delegation, and the abstraction that fits delegation is a contract. We state five tests that an artifact must pass to serve as the boundary between a person and machine-written code, and argue that prompts, reviewed code, tests and formal specifications each fail at least one. We then give a construction designed to pass all five for decision logic over finitely many cases; two of the five hold only under conditions we state. The person approves two kinds of thing: outcomes for a few concrete cases, and licenses, which are structural statements about how outcomes extend to other cases. The full table of outcomes is computed from these, and whatever cannot be computed is reserved for the person. A simple theorem shows that confirming a small certificate set either establishes that the code does what the person intends on every case or exposes a disagreement, under two assumptions about the person and none about the model. On a 2,016-case example, a prototype reduces review to seven licenses and thirteen cases, and shows where that review fails when licenses are accepted carelessly. We separate what is proved, what is borrowed, and what is untested.

## 1. Introduction

"The hottest new programming language is English" [1]. The stronger form of the claim is an analogy between two mappings: a compiler maps a programming language to machine code, an agent maps a request to a programming language, and so the second will displace the first as the level at which people work. The analogy has been stated in peer-reviewed form [2] and criticized on three grounds: that LLMs are non-deterministic [4], that "the abstraction is not complete" because the programmer must still read the generated code [3], and that the input is underspecified [5, 6]. Dijkstra's older warning stands behind all three: he suspected that machines programmed in our native tongues would be "as damned difficult to make as they would be to use" [7]. They turned out not to be difficult to make. Whether they are difficult to use soundly is the open question.

This paper asks that question in a specific form. If the agent is not a compiler, and English should not be compiled, where is the abstraction boundary between a person and machine-written code, and what is the abstraction? Our answer has three parts.

- **Where the boundary is.** It lies between the decisions the person owns and the decisions they release. It is not at the prompt and not at the code.
- **What the person holds.** A contract built from judgments: outcomes for concrete cases, and general statements about how those outcomes extend. Each part can be judged on its own, and a small trusted procedure expands the parts into the full behavior.
- **What the code is.** Evidence that the contract can be met. A machine checks it, nobody needs to read it, and any code that passes can replace any other.

The paper makes four contributions.

1. An argument that the failure of the compiler analogy is a failure of completeness, with the consequence that a boundary for delegated work needs three zones where a compiler's needs two (Section 2).
2. Five tests for a boundary artifact, applied to the candidates in current use (Section 3).
3. A construction for decision logic over finitely many cases: contracts made of cases and licenses, with a certificate theorem that says what a person's review establishes (Sections 4 and 5).
4. A worked example with a prototype, including a comparison with asking only where sampled readings of the request disagree (Section 6).

Much of the mathematics in Section 4 is known in other fields, and we say where. What we did not find in the literature is its use for a person approving the behavior of machine-written code, the reserved zone as part of the boundary, and the test list. Those absences are statements about searches we ran in November 2026, not proofs. Nothing here has been tested with human participants.

## 2. Why a prompt cannot be compiled

### 2.1 A boundary allocates decisions

Parnas proposed that a system be divided by beginning "with a list of difficult design decisions or design decisions which are likely to change. Each module is then designed to hide such a decision from the others" [8]. On this view an abstraction boundary is an allocation of decisions. Above the line are the decisions the user of the abstraction makes and may rely on. Below it are decisions that are hidden and free to change.

The compiler boundary is the clearest case. The correctness of a compiler has been defined since McCarthy and Painter as preservation of the meaning of the source program, with the semantics of the source language given independently of the compiler [9]. The user decides everything the language semantics makes observable. The compiler decides the rest: instruction selection, register allocation, layout.

### 2.2 Repeatability is not the property

The usual objection to the analogy is that an agent gives different code on each run. That is true and measured: in one study of GPT-3.5 with temperature 0, between 18% and 44% of problems, depending on the benchmark, had no test on which all five programs from five separate requests gave the same output [39]. But repeatability is not what makes a compiler an abstraction. Others have said so informally: "The difference between compilers and LLMs is not determinism" [6], and what changes with language models "isn't primarily nondeterminism" but that "the programming interface is functionally underspecified by default" [5].

The compiler literature supports the point directly. Leroy's account of verified compilation says: "If the source language is not deterministic, compilers are allowed to select one of the possible behaviors of the source program" [10]. The C standard defines unspecified behavior as behavior for which it "provides two or more possibilities and imposes no further requirements on which is chosen in any instance" [11]. Two conforming C compilers produce different machine code from one source file, and both are correct. What is required is that every output stay within the set of behaviors the source semantics allows.

Conversely, a model pinned to fixed weights and zero temperature is perfectly repeatable and still not a compiler. Its repeatability is the repeatability of an arbitrary choice.

### 2.3 Completeness is the property

The difference is in the input. When compilation starts, every decision above the line has already been made, because the source text is a complete description relative to the language semantics. The compiler adds no information about what the user wants.

When generation from a prompt starts, most decisions above the line have not been made. The request "Engineers can deploy from 9 to 5 on weekdays, unless there is a release freeze. Admins can deploy at any time" does not say whether 17:00 is inside the window, whether a freeze stops admins, or what happens to anyone who is neither. The agent must decide, and it decides silently, in the same act in which it makes implementation choices. Intent-relevant decisions leak below the line, and the person cannot see which.

So compiling is translation and prompting is delegation. Economics has a name for an agreement that cannot list every contingency: an incomplete contract. Its theory turns on who holds the residual rights, meaning the right to decide whatever the contract does not specify [14, 15]. Hadfield-Menell and Hadfield applied incomplete contracting to the specification of objectives for AI systems [16]; we did not find it applied to coding assistants. In prompt-driven coding the residual rights sit with the model. We take the position that they belong to the person.

### 2.4 Three zones

A boundary for delegated work therefore needs a category that a compiler's boundary never needed: decisions that belong to the person and have not yet been made. We divide behavior into three zones.

- **Fixed.** The person decided it, or it follows from what they decided under rules they approved. Code must match, and the check is exact.
- **Free.** The person released it. Implementations may differ here, and the difference does not matter to the person.
- **Reserved.** Nobody has decided. Code has no authority here: a call on such a case is declined at run time or returned to the person.

The classical tradition has the first two zones only. In design by contract, when a precondition does not hold, "the routine is not bound to do anything" [12]. What the contract does not cover is left to the implementation, so in our terms silence is free. Treating a prompt as the boundary applies the same rule to English: everything unsaid is free. That rule is sound for a complete input and unsound for an incomplete one. The reserved zone is a departure from the tradition, and it is the part of our proposal that responds to incompleteness. A neighboring precedent is the Catala language for legislation, where two applicable rules with no stated priority are not resolved by the implementation: the program stops with a conflict error [35].

## 3. Five tests for a boundary artifact

For an artifact to serve as the boundary between a person and machine-written code, we propose that it must pass five tests.

1. **Meaning.** It defines which behaviors are acceptable, independently of any model.
2. **Ownership.** The person can establish that it says what they meant, at a cost they can afford, without reading code and without writing formal notation.
3. **Conformance.** A checker that trusts neither the model nor the code can decide whether given code is acceptable.
4. **Substitution.** Any two acceptable implementations are interchangeable for everything the person approved.
5. **Silence.** Where the artifact says nothing, nothing is decided on the person's behalf without their knowledge.

Tests 1, 3 and 4 restate familiar requirements: a specification with a meaning of its own, a way to decide whether an implementation satisfies it, and substitutability of the implementations that do [13]. Tests 2 and 5 are the ones delegation adds. A programmer passes test 2 trivially for source code, because they wrote it. A person who did not write the artifact has to come to own it some other way.

**Table 1. Candidate boundaries against the five tests.**

| Candidate | Meaning | Ownership | Conformance | Substitution | Silence |
|---|---|---|---|---|---|
| The prompt | no | trivially | no | no | no |
| Reviewed code | yes | no, at volume | yes | no | no |
| Tests | cases run only | if the person wrote them | yes | cases run only | no |
| Formal specification written by a model | yes | no | yes | yes | no |
| Formal specification written by the person | yes | no | yes | yes | no |
| Cases and licenses (Section 4) | yes | under stated assumptions, untested with people | yes | yes | within the scope |

*The prompt* has no semantics, so nothing below it can be checked against it. *Reviewed code* is the boundary in common use. It keeps the programming language as the level at which people work, so the agent adds no abstraction: every regeneration must be reviewed again, and there is evidence that people who use AI assistants write less secure code while believing it more secure [38]. *Tests* have a meaning only on the cases they run. When a model writes them the ownership problem returns: one recent study reports that 42.7% of generated test suites contained no test that distinguished the competing readings of an underspecified decision point in the requirement [22].

*Formal specification* is the answer most often proposed in recent writing. Kleppmann expects that with machine-checked proofs "we wouldn't even need to bother looking at the AI-generated code any more", and adds that "the challenge will move to correctly defining the specification" [18]. Meyer argues for combining "the creativity of artificial intelligence with the rigor of formal specification methods" [19]. Djinnlang has programmers write formal specifications under an unambiguity constraint that "leaves the LLM no leeway on program semantics", so that "the generated code never needs to be read" [20]. That design passes tests 1, 3 and 4 and has a fixed zone and a free zone. It handles ownership by having the person write formal notation, which test 2 excludes and which is Dijkstra's position restored: the person is programming again, in a harder language. On silence it follows the classical rule: whatever the specification leaves open is free for the implementation. When a model writes the specification instead, test 2 fails outright. Lahiri names this as the central difficulty: "there is no oracle for specification correctness other than the user" [17]. Informal specifications in Markdown do not change the picture. A review of three such tools found no general definition of what a specification is, and the reviewer would "rather review code than all these markdown files" [21].

The open problem, then, is a boundary artifact with a formal meaning that a person can own without writing or reading formal text. The rest of this paper is one answer for one class of software.

## 4. A construction: contracts from cases and licenses

### 4.1 The idea

A person can approve only something small, yet it must determine something large. So the artifact must be a description of behavior with two properties: each of its parts can be judged on its own, and a small trusted procedure expands the parts into the full behavior. English is small and each sentence can be judged, but it expands into many behaviors. Code expands into one behavior, but its parts cannot be judged without reading code. Tests can be judged, but they expand only into themselves.

Any expansion from a few cases to many requires an inductive bias [36]. In prompt-driven coding the bias is the model's, and it is invisible. In programming by example it is the synthesizer's search space and ranking; Peleg's formulation is that "the human can create bias for us" [37], and syntax-guided synthesis lets the user supply it as a grammar [40]. We make the bias a set of explicit statements that the person approves one by one, and we make them statements about behavior instead of about syntax.

A contract contains two kinds of approved content.

- A **decision** gives one case an outcome: "an engineer on Monday at 17:00 with no freeze is refused."
- A **license** says how outcomes extend from case to case and assigns no outcome to any case: "a more privileged role never has fewer permissions"; "Monday to Friday are interchangeable"; "the allowed times form one interval"; "when there is a freeze, day, role and time do not matter."

From here on, "decision" has this narrow sense. Nobody approves the table of outcomes. It is computed.

### 4.2 Definitions

Let X be a finite set of cases and O a finite set of outcomes; together they are the *scope*. A *table* is a function t : X → O. In the running example a case is a combination of four *factors* (day, freeze, role, time), so X has 7 × 2 × 3 × 48 = 2,016 cases, and O = {allowed, refused}.

A *license* is a finite set of constraints on tables, each of the form "if t(x₁) = o₁ and ... and t(xₖ) = oₖ then t(y) = o". The four kinds of license we use compile to such constraints with at most two premises: equalities for interchangeable values and for factors that do not matter under a *guard*, which is a condition on the other factors such as "when the role is admin"; one-premise implications for monotonicity; two-premise implications for intervals (if x and z are allowed and y lies between them, y is allowed). For a set Λ of licenses, a table is *lawful* if it satisfies every constraint, and L(Λ) is the set of lawful tables.

A set of decisions is a partial table d. The *models* of a contract (Λ, d) are M(Λ, d) = { t ∈ L(Λ) : t agrees with d }. This set is the contract's meaning. A case x is *fixed* with outcome o if every model gives it o, and *open* if two models disagree on it. A contract with no models is inconsistent.

The *closure* cl(Λ, d) is the partial table obtained from d by applying the constraints until nothing changes, in both directions: a constraint whose premises hold yields its conclusion, and a constraint whose conclusion is contradicted, with all premises but one holding, yields the negation of the remaining premise (with two outcomes, the other outcome). This procedure is known as unit propagation. A case that closure assigns is *derived*. Closure is sound: every derived case is fixed. It need not derive every fixed case, and it can never assign a wrong outcome. Propagation is the only reasoning the person has to trust. They also have to trust that the scope lists the right cases, that the wording of each license matches its constraints, and that the code is deterministic.

The three zones of Section 2.4 now have working definitions. The fixed zone is the derived cases. The reserved zone is every other case in the scope; a case that is fixed but not derived is treated as reserved, which errs on the side of asking. The free zone holds everything the scope does not make observable, and, in an extension we do not develop here, cases for which a decision allows a set of outcomes.

### 4.3 What a review establishes

Let c be a lawful table, for example the behavior of a piece of code. A *certificate set* for c under Λ is a set S ⊆ X such that cl(Λ, c restricted to S) = c. The outcomes on S, together with the licenses, determine the whole table. A weaker, *semantic* certificate asks only that c be the single model of the contract formed from S. In learning theory the size of a smallest semantic certificate is the specification number of c in the class L(Λ) [29], equivalently the length of an optimal teaching sequence [28]. A certificate set in our sense is also a semantic one, so it is at least that large, and equally large when closure derives every fixed case.

**Theorem 1 (confirmation).** Let c and i be lawful tables under Λ and let S be a certificate set for c. If i agrees with c on S, then i = c.

*Proof.* The table i is lawful and agrees with c on S, so i is a model of (Λ, c restricted to S). Closure is sound, so every case it assigns has the same outcome in all models, and it assigns every case the outcome c gives. Hence i = c. ∎

Read i as the person's intent. The theorem says that if the intent obeys the licenses, then asking the person about the cases in S has exactly two results: every answer matches, and the code does what the person intends on every case in X; or some answer differs, and a disagreement is in hand. There is no third result.

Three things about this statement matter.

First, both assumptions are about the person, and neither is about the model. They are that the intent, taken as a table over the scope, obeys the endorsed licenses, and that the person's answers report it correctly (Section 4.6). That c is lawful is checked by machine over all of X. No assumption is made about the model that wrote the code or about how many alternatives it considered. Interactive disambiguation in its classical form guarantees its result because the hypothesis space is complete by construction [23, 24]; with language models the space becomes whatever candidates were sampled, and the one direct measurement we found of how completely models list the readings of an ambiguous request reports that its best system listed every valid reading for 18.8% of the questions on the harder of its two benchmarks [25]. Theorem 1 replaces "the intent is among the sampled candidates" with "the intent obeys the licenses the person approved". The second statement describes a class of tables defined by structure, where the first describes a handful of samples.

Second, the statement is an instance of a known pattern. In the testing theory of Bernot, Gaudel and Marre, a test set T is adequate under a hypothesis H when "if AP validates H then Success(T) ⟺ AP ⊨ Ax", and "stronger hypotheses will result in smaller test sets" [30]. Our use reverses the roles. The system under test is the person's intent, the hypothesis is the licenses, and the test set is the certificate.

Third, the theorem is short because the definition carries the weight. The work is in finding licenses that people will endorse and that make S small.

### 4.4 How small can S be

**Proposition 2 (necessity).** If t′ is a lawful table different from c, every certificate set for c contains a case on which t′ and c differ.

*Proof.* Otherwise t′ would be a model of the contract formed from S, and closure, being sound, could not assign c's outcome to a case where t′ differs. ∎ This is Theorem 1 read in the other direction.

So if a single case, or a single class of cases that the licenses equate, can be flipped and leave the table lawful, that class must be represented in S. We call such classes *independent*; they are bits of information that only the person can supply. Counting them gives a lower bound that the prototype reports alongside the certificate it finds. In the example, the engineer's window on a weekday has four: the last refused time before it, its first and last allowed times, and the first refused time after it.

For monotone structure the bound is tight and classical. Mannila and Toivonen show that verifying a monotone theory needs, in the worst case, exactly the evaluations on its border, the maximal members and minimal non-members [26]. For monotone Boolean functions, any learner that asks for the value at chosen points needs at least as many questions as the function has terms when written out from the allowed side, plus its terms when written out from the refused side [27]; the worst case over all monotone functions of n variables is the bound of Korobkov and Hansel [31]. In our terms: for a rule that is monotone in its factors, the person must see each lowest allowed case and each highest refused case, and need see nothing else. The border is roughly as large as the rule written out from both sides, which is why we expect certificates to be small for logic that people can state in a few sentences. That expectation is empirical and untested (Section 8).

We know of no efficient general method for finding a smallest certificate. The prototype starts from the independent classes, extends greedily if they do not suffice, and reports when its result meets the lower bound, which makes it a minimum. In every case we ran, the independent classes alone sufficed.

**Proposition 3 (search and verification).** Suppose that by any process, with any assistance, the person has answered the cases in a set Q, and the contract (Λ, i restricted to Q) has i as its only model. Then Q is a semantic certificate for i, and |Q| is at least the specification number of i.

This is immediate from the definitions, and it has a consequence worth stating. A better model proposes the right table sooner, so fewer rounds of review end in rejection. For a fixed set of endorsed licenses, it cannot reduce the number of cases the person must judge in the final, successful round. Model quality lowers the cost of search and leaves the cost of verification where it was. The same separation appears in Mannila and Toivonen's analysis of guess-and-correct algorithms, whose bound on evaluations joins the error of the guess with a border term that remains however good the guess is [26], and in the lower bounds that relate query complexity to teaching dimension [24, 32]. It is the precise sense in which an agent is not a compiler. Better licenses can lower the count, as Table 2 shows; a better guess cannot.

### 4.5 The review protocol

The protocol needs no step in which a model proposes readings of the request.

1. The model writes code from the request.
2. The checker runs the code on every case and tests which licenses from a library hold in its behavior. This step is mechanical and exact.
3. The person endorses the licenses they intend and rejects the rest.
4. The checker computes a certificate set under the endorsed licenses, and the person judges each case in it.
5. If every case is confirmed, the code is accepted, and the endorsed licenses and confirmed cases become the contract. If a case is rejected, the rejection is recorded as a decision and the code goes back to the model.

Later code, from any model, is checked against the contract, never against the request (Section 5.1).

When every case in the certificate is confirmed, every case in the scope is derived and nothing is reserved. Reserved cases arise in four ways: the person rejects or withholds a license, the person defers a case, the code's literals refine the scope (Section 5.2), or a later change withdraws a decision (Section 5.3).

Beside the certificate, the prototype shows *contrast pairs*: for every kind of place where a single change flips the outcome, one pair of cases that differ in that one respect. "Monday 16:30, allowed; Monday 17:00, refused." Contrast pairs carry no guarantee of their own. They add redundancy at boundaries, where ambiguity tends to sit, and they resemble the pairs required by MC/DC, a coverage criterion from avionics software in which each condition must be shown to change the outcome on its own [41]. Each kind of flip usually has many eligible pairs, and which one is shown matters (Section 6.3).

### 4.6 When the person is wrong

Theorem 1 assumes that the person's intent obeys the licenses they endorsed and that their answers are correct. Both can fail.

*A wrong answer on a certificate case.* An independent class carries information that nothing else determines, so no structure can cross-check it: a wrong answer there is indistinguishable from a different intent. Only repetition detects it, and the theory of searching with a responder who sometimes errs gives the cost [34]. The protocol has little repetition. In the example each certificate case also appears inside a contrast pair, which gives a second look in a different framing; for larger certificates that does not hold, and repetition would have to be added deliberately.

*A wrongly endorsed license.* This is the serious failure. If the intent breaks an endorsed license only on cases that are not shown, nothing in the review reveals it. Random probes of derived cases help little when the deviation is small: if a fraction ε of the unshown cases would reveal the disagreement, r probes all miss with probability (1 − ε)ʳ, and for the intents that our prototype's review missed, ε was between 0.002 and 0.040 (Section 6.3), so twenty probes would catch the smallest deviation about one time in twenty-five. The bound also depends on ε being that fraction; it does not follow from weaker notions of distance from a structural property. The protection that matters is that people reject licenses they do not hold. Whether they do is an empirical question we have not tested. In the one earlier system we found where an expert was asked to confirm a monotonicity assumption before answering case questions, the authors report that the dialogue that followed confirmed it [33], which is encouraging and not evidence of reliability.

## 5. Below the boundary

### 5.1 What conforming code must do

Code conforms to a contract when it gives the derived outcome on every derived case and obeys every license on every case, reserved ones included. The second condition keeps the code's behavior on reserved cases consistent with what the person approved, and it gives code a job the table does not have. The derived table can be partial. Code is total, and on reserved cases it chooses, within the licenses. Because the choice there has no authority, deployed code is guarded: a call that lands on a reserved case is declined or queued as a question. The queue is a form of elicitation driven by use, since the cases that arrive in practice are the ones worth deciding.

### 5.2 Beyond the listed cases

Real inputs are not half-hour slots. A check over a grid can pass while behavior between grid points is wrong, and the grid is then a silent assumption. Restricting what code may observe removes it.

**Proposition 4 (regions).** Let V be a totally ordered set and P a deterministic program with an input v from V. Suppose v is used only as an operand of order comparisons with literals from a finite set Θ: it is not returned, stored, passed on, or compared with another input. If v and v′ stand in the same relation to every literal in Θ, then P gives the same result on v and v′, all other inputs being equal.

*Proof.* By induction on the execution: every comparison P performs returns the same truth value on v and v′, and v affects nothing else, so the two executions are identical. ∎

The literals divide V into at most 2|Θ| + 1 regions: each literal alone, and each gap between consecutive literals. One representative per region decides the program's behavior on all of V. With several such inputs the regions multiply. If the contract's cases are the regions formed by its own decided points together with the code's literals, the finite check holds for every value, including values on no grid. This is the region construction of timed automata [42] applied to decision code, and the analogous result for values that code may only test for equality is data independence [43]. It also belongs to the family of complete test theories, in which a finite test suite is a proof under a hypothesis about the implementation [30, 44]. Here the hypothesis need not be assumed. A language can enforce it, and a checker can test it on the syntax of the submitted code, as Cedar obtains decidable analysis by language design [45].

The consequence we did not find elsewhere is that *the code's own literals refine the contract's scope*. If the contract decides 16:30 as allowed and 17:00 as refused, and a model writes a comparison with 16:45, the checker adds regions around 16:45. The closure cannot decide them, so they are open, and they return to the person: either as a question about the gap or as a license ("only half-hour boundaries matter"). Section 6.4 shows three programs that agree on every half-hour point and differ from one another on up to 29 minutes of the day.

### 5.3 Change

Each derived case rests on some set of decisions and licenses. Recording these supports is the business of truth maintenance [46] and of provenance for derived facts [47]. When a decision is withdrawn, the cases that lose every support become reserved, and a case with a second derivation stays derived; code that conformed still conforms, because the contract now asks less. When a decision is replaced, outcomes can change, and code must be rechecked wherever a derivation changed. The prototype computes one minimal support for a given case: "engineer, Wednesday, no freeze, 12:00: allowed" rests on two decisions (Monday at 09:00 and at 16:30) and two licenses (weekdays are interchangeable; the allowed times form one interval). Supports also assign responsibility: when an outcome is disputed, they name the human decisions it rests on, or show that it was the code's choice on an open case.

### 5.4 Event handlers

A common example in discussions of agent-written code is "if someone clicks Pay twice, don't charge them twice". It assigns no outcome to any case, so it is a license: idempotence of an event. Together with independence between orders, such licenses should reduce the space of event histories to a small quotient that can be explored exhaustively, in the way that decomposition by key speeds up linearizability checking of concurrent histories [48]. We state this as a conjecture. We have not worked out the size of the scope that suffices.

## 6. A worked example

We implemented the construction in about 840 lines of Python with no dependencies and ran it on the deploy-window request of Section 2.3. The scope has 2,016 cases, in the same order as the deploy window example of this repository. Four readings of the request, which differ on whether a freeze stops admins and whether 17:00 is inside the window, disagree on 341 of them. Every figure in this section is computed by the prototype; the full output is in `results.txt`. It is one example, and the intents in Section 6.3 were written by us after the method was designed. It illustrates the mechanism and is not an evaluation.

### 6.1 What a reviewer is shown

Take code that implements the reading "a freeze stops admins, and 17:00 is closed". The prototype tabulates it, finds the licenses that hold, drops those that do not shrink the certificate, and is left with seven:

- Monday to Friday are interchangeable.
- A more privileged role never has fewer permissions.
- When there is a freeze, day, role and time do not matter.
- When the role is admin, day and time do not matter.
- When the day is Saturday or Sunday and the role is engineer, freeze and time do not matter.
- When the role is contractor, day, freeze and time do not matter.
- The allowed times form one interval.

Under these, four cases determine all 2,016, and four is the minimum: an engineer on Monday with no freeze at 08:30 (refused), 09:00 (allowed), 16:30 (allowed) and 17:00 (refused). Nine contrast pairs add nine further cases, among them an admin at midnight with and without a freeze, and an engineer against a contractor at 09:00. The reviewer judges seven statements and thirteen cases. These figures are for the half-hour grid; Section 6.4 takes up what the grid hides.

One feature of this result should be stated plainly. No certificate case involves a contractor or an admin. All 672 contractor cases are derived as refused from the contractor license and the role order, although the request never mentioned contractors. A contractor appears on the screen in one contrast pair. Whether the person notices that the code has settled the contractor question rests on their reading of one license and one pair.

**Table 2. Certificate size as the seven licenses are added, in one order.**

| Licenses endorsed | Certificate size |
|---|---|
| none | 2,016 |
| weekdays are interchangeable | 864 |
| and the role order | 432 |
| and "the allowed times form one interval" | 266 |
| and the four "does not matter" licenses | 4 |

The order of the rows is arbitrary, and the saving credited to a license depends on it. A fairer measure withholds one license at a time and leaves the other six.

**Table 2b. Certificate size when one license is withheld (4 with all seven).**

| License withheld | Certificate size |
|---|---|
| When there is a freeze, day, role and time do not matter | 5 |
| A more privileged role never has fewer permissions | 6 |
| When the role is admin, day and time do not matter | 10 |
| Monday to Friday are interchangeable | 20 |
| When the role is contractor, day, freeze and time do not matter | 21 |
| The allowed times form one interval | 48 |
| On Saturday or Sunday, for an engineer, freeze and time do not matter | 100 |

Every license buys something, and they are far from equal. A person could use such figures to decide which assumptions are worth granting. The prototype does not yet show them.

The other three readings give similar results: seven or eight licenses, a certificate of four, twelve or thirteen cases shown.

### 6.2 A bug no reading anticipated

A shorter implementation treats everyone who is not an admin as an engineer, so contractors may deploy in working hours. It differs from the intended table on 80 cases. Its behavior is still regular: the prototype finds seven licenses, all of which the intended table also obeys, so a person holding that intent would accept them all. The certificate for this code contains "contractor, Monday, no freeze, 09:00: allowed" and the same at 16:30, because for this code the contractor cases are the border. The reviewer rejects both. Nobody had to propose a reading in which contractors deploy; the structure of the code's own behavior put the question on the screen.

### 6.3 Hidden intents

We simulated a person with a hidden intent reviewing code that implements the reading of Section 6.1. Thirteen intents differ from the code: the three other readings, and ten variants that change one thing, such as a lunch break, an earlier closing time on Fridays, or contractors treated as engineers. We compared three procedures, and one addition to the first.

- *Sampled readings.* Ask only where the four readings disagree, taking the first such case each time, and adopt the reading that survives. This is the discriminative questioning of stage 3 of reliance, the proof of concept in this repository [55]; TiCoder applies the same idea to sampled programs and generated tests [49]. It asks two questions.
- *The printout.* Before adoption, stage 3 of reliance also shows the maintainer up to five rows of each clause of the adopted table, spread from its first covered case to its last. Here one clause covers all 2,016 cases, so the rows are cases 0, 504, 1008, 1511 and 2015. We count a row that shows a difference as caught.
- *Review A, every license accepted.* The person accepts all seven licenses without checking them against their intent, then judges the thirteen cases.
- *Review B, faithful acceptance.* The person accepts only those of the seven licenses that their intent obeys. The certificate is recomputed under the accepted ones.

Each kind of contrast pair, and each certificate class, has between five and several hundred eligible cases. The prototype shows the lowest-numbered one, which means Monday at the earliest time. That rule is arbitrary, so Table 3 also reports whether an intent is caught whichever eligible cases are shown.

**Table 3. Thirteen intents that differ from the code, and one that does not.** "Caught" means at least one displayed case disagrees with the code.

| Intent | Cases that differ | Sampled readings | Printout | A: certificate | A: with pairs | A: whatever is shown | B: licenses accepted, certificate size, certificate cases that disagree |
|---|---|---|---|---|---|---|---|
| The code's own reading | 0 | right | n/a | n/a | n/a | n/a | 7, 4, 0 |
| Admins ignore a freeze | 336 | right | n/a | missed | caught | caught | 6, 5, 1 |
| Admins ignore a freeze, 17:00 open | 341 | right | n/a | caught | caught | caught | 6, 5, 2 |
| 17:00 open | 5 | right | n/a | caught | caught | caught | 7, 4, 1 |
| Contractors deploy like engineers | 80 | missed | missed | missed | caught | caught | 6, 21, 16 |
| Engineers have a lunch break | 10 | missed | missed | missed | missed | not always | 6, 48, 2 |
| Engineers stop at 15:00 on Fridays | 4 | missed | missed | missed | missed | not always | 6, 20, 1 |
| Saturday is a working day | 16 | missed | caught | missed | caught | not always | 6, 100, 16 |
| The window opens at 08:00 | 10 | missed | missed | caught | caught | caught | 7, 4, 1 |
| The window closes at 18:00 | 10 | missed | missed | caught | caught | caught | 7, 4, 1 |
| Admins in a freeze only in working hours | 80 | missed | missed | missed | missed | not always | 5, 154, 16 |
| Engineers never deploy on Fridays | 16 | missed | missed | missed | missed | not always | 6, 20, 2 |
| Admins never deploy on weekends | 96 | missed | missed | missed | caught | caught | 6, 10, 4 |
| Nobody deploys from 00:00 to 05:00 | 70 | missed | caught | missed | caught | not always | 6, 10, 3 |

*Sampled readings end right for the three intents in the sample and wrong for the other ten.* We wrote those ten to lie outside the sample, so the count is by construction. The point is what happens then: the procedure adopts a wrong table and gives no signal. With two outcomes it cannot do otherwise, because every answer selects some reading.

*The printout catches by position.* Its five rows show a difference for two of the ten: case 1511 is an engineer on Saturday, and case 0 is an admin at midnight. Spreading the rows over the table helps, and a printout has no condition under which it cannot miss.

*Review B catches all thirteen.* This restates Theorem 1 and adds no evidence for it, because the simulated person is an oracle for whether their intent obeys each license. What the column does show is cost: the certificate ranges from 4 to 154 cases.

*Review A depends on which cases are shown.* Under the prototype's rule the four certificate cases catch four of thirteen and the contrast pairs raise that to nine. Seven of the thirteen are caught whatever eligible cases are shown. Every one of the thirteen is caught by some choice of cases; the lunch break, for example, is caught if the pair that contrasts an engineer with and without a freeze is shown at 12:00. So which cases to display is a design problem this paper does not solve. In review A the licenses do no work: detection comes from thirteen displayed cases, and we did not compare against thirteen boundary cases chosen some other way. On certificate cases alone, review A catches four intents against three for sampled readings, and it misses a deviation of 336 cases (admins ignore a freeze), which the two reading questions get right.

*Cost rises when the code's regularities are not the person's.* When the intent treats Saturday as a working day, the person rejects the weekend license and the certificate grows to 100 cases: the four of Section 6.1 and all 48 time slots on each weekend day, because confirming that a line is entirely refused takes every slot when only the interval license applies. The prototype can offer only the regularities the code has, and cannot yet accept a license the person states.

The comparison is not like for like. Sampled readings cost two answers. Review costs seven judgments of statements and thirteen of cases when every license is accepted, and up to 154 cases when some are not. "Right" means the correct table was adopted; "caught" means one case was rejected, after which the code goes back to the model, and we did not simulate the rounds that follow. The difference we claim is one of kind. Each procedure is sound under a condition. For sampled readings the condition is that the intent is among the samples, which the person has no means to inspect. For review it is a list of statements that the person reads and accepts one at a time.

### 6.4 Minutes instead of half hours

This is a separate demonstration on one factor. Three one-line programs for the engineer's window end it with `t < "17:00"`, `t <= "16:30"` and `t < "16:45"`. They agree on all 48 half-hour points and differ, pair by pair, on 29, 15 and 14 of the 1,440 minutes of the day. A check on the grid cannot tell them apart. The prototype reads the literals from each program's syntax and confirms that the time is used only in order comparisons with literals.

The four decided points alone give nine regions. The literals of the first two programs coincide with decided points and add nothing. The third program's literal, 16:45, splits a gap and gives eleven regions: here the code refines the scope. All three programs are constant on every region, as Proposition 4 requires. The contract, which is the four decisions and the interval license, leaves four regions reserved: 08:31 to 08:59, 16:31 to 16:44, 16:45 itself, and 16:46 to 16:59. The programs differ only there. If the person decides the whole gap before 17:00 is allowed, the first program conforms; if refused, the second; if allowed up to 16:44, the third. Other answers are possible, and some reject all three. In each case eleven region checks give the same verdicts as 1,440 minute checks.

## 7. Related work

*The analogy and its critics.* Section 1 cites the statement of the analogy [1, 2] and the three lines of criticism [3, 4, 5, 6]. Our argument is closest to the underspecification line. It adds the grounding in compiler correctness and the consequence for the shape of the boundary.

*Specifications as the boundary.* The formal branch [17, 18, 19, 20] and the informal branch [21] agree that someone must still validate the specification. We take that step as the subject.

*Asking the person.* Oracle-guided synthesis asks about inputs that distinguish candidate programs [23] and shows that the number of queries is at least the teaching dimension of the candidate class [24]. TiCoder shows the person a generated test that splits sampled programs; in a study with fifteen programmers, the mean rate of picking out the correct code suggestion rose from 0.40 to 0.84 with its pass/fail variant (the other variant reached 0.64, which was not significant) [49]. This is the strongest evidence we know that judging concrete cases helps. A recent method records the person's choice on an input that separates two readings as an executable check [22]. All of these discriminate among candidates that a model or a grammar supplied. None computes what must be reviewed to confirm one candidate against a class defined by approved structure.

*Experts, structure and derived consequences.* The combination of expert answers with a structural assumption, and the computation of what follows, is established outside software. Kovalerchuk and co-authors restored two nested monotone Boolean functions for breast-cancer diagnosis from a medical expert's answers to 36 or 42 questions, depending on the approach, where each function had 2,048 cases, using monotonicity to extend each answer to other cases [33]. Robust ordinal regression computes, from a decision maker's comparisons, the preferences that hold in every compatible value function and those that hold in at least one [50]; the first corresponds to our fixed, and what is in the second but not the first to our open. Learning from hints uses invariance and monotonicity as knowledge supplied apart from the examples [51]. In the theory of legal precedent, a decided case constrains later cases that are at least as strong for the same side [52]. Our construction differs in three ways: it starts from a conjecture, so the person confirms a border instead of rebuilding a function; it admits several kinds of license at once; and it is applied to the behavior of machine-written code, with the reserved zone as the default for what is not derived.

*Testing.* Licenses are metamorphic relations [53], used here to propagate a person's judgments instead of to detect failures. Semi-proving extrapolates from tested inputs to related untested ones by proving such relations symbolically [54]. Complete test theories [30, 44] supply the logic of Sections 4.3 and 5.2.

*Not covered.* Three neighboring traditions deserve a closer comparison than we have made: completeness and consistency checking of decision tables and tabular requirements; equivalence-class and domain testing, which partition inputs by the predicates in the code; and the inference of likely invariants from observed behavior for a person to confirm.

## 8. Limits and open questions

*The scope is a decision nobody checks.* The factors and values that define the cases are themselves chosen, and a factor nobody thought of, such as public holidays, is invisible to everything in this paper. Flagging vocabulary that does not trace to the request, and logging calls that fall outside the scope, are mitigations and no more.

*The guarantee rests on honest endorsement.* Theorem 1 is conditional on the person's intent obeying the licenses they endorse. Table 3 shows what happens otherwise. We do not know how reliably people judge statements such as "the allowed times form one interval", how the wording and the accompanying examples affect that, or whether judging thirteen cases and seven statements is in practice more reliable than reading ten lines of code. The claim that people recognize correct behavior on cases more reliably than they state rules is supported only in part by the literature we found, and no study compares the two directly for this purpose.

*The license library is small and the code proposes.* The prototype offers only regularities that hold in the code. A person whose intent has a regularity the code lacks cannot express it, and cost rises sharply (Section 6.3). Some natural intents fit no license in the library, and then the certificate is the table.

*Finite quotients only.* The construction is exact for functions whose inputs reduce to finitely many cases, by enumeration or by Proposition 4. It says nothing about numerical code, interfaces, or performance. Event handlers are a conjecture (Section 5.4). Composition of contracts across components is not addressed.

*Free outcomes.* The free zone for observable behavior, in which a decision allows several outcomes, needs closure over sets of outcomes. The theory is refinement and should carry over; we have not implemented it.

*The grid.* The headline figures are for a half-hour grid. On the minute scale the same four decisions leave gaps reserved, and settling them costs further answers or a further license (Section 6.4).

*One example.* All measurements come from one request and intents we wrote.

*Novelty.* The searches behind our statements of absence covered English-language sources to November 2026 and did not reach every neighboring field; inductive logic programming and the economics of software contracts were not searched.

The proposal makes predictions that a study could refute.

1. For decision logic that people state in a few sentences, minimum certificates under a modest license library are a small multiple of the number of rules, and far smaller than a constant fraction of the table.
2. People reject licenses their intent violates often enough that certificate review misses fewer intended behaviors than code review or review of model-written tests, at equal time.
3. Independent models given the same contract and the checker's reports produce conforming code within a few attempts.
4. Model-written decision code regularly introduces comparison literals that are not decided points of the contract, so that the scope refinement of Section 5.2 finds open regions in practice.

## 9. Conclusion

If people stop reading most machine-written code, they can do so soundly only where something else carries the meaning. That something cannot be the prompt, because a prompt is incomplete and its completion is a set of decisions somebody has to own. It need not be a formal specification that the person writes, either. We have argued that it can be a record of the person's judgments: a few outcomes, and the structural statements that let those outcomes speak for the rest, with everything the record does not reach held back for the person instead of settled by the model. For decision logic over finitely many cases this is constructible today, and its central guarantee is a two-line theorem whose assumptions are about the person alone. Whether people can meet those assumptions reliably is the question the next stage of this work must answer.

## References

Every quotation and number in this paper was checked against its source on 30 November 2026. † marks a reference whose details come from an index, an abstract or a secondary source; the work itself was not read.

1. A. Karpathy. "The hottest new programming language is English." Post on X, 24 January 2023. Documented in Quote Investigator, "Quote Origin: The Hottest New Programming Language Is English", 20 October 2024, quoteinvestigator.com/2024/10/20/hottest-program/.
2. F. S. Marcondes, J. J. Almeida, P. Novais. Large Language Models: Compilers for the 4th Generation of Programming Languages? SLATE 2023, OASIcs 113, pp. 10:1-10:8. doi:10.4230/OASIcs.SLATE.2023.10.
3. A. Sarkar, A. D. Gordon, C. Negreanu, C. Poelitz, S. Srinivasa Ragavan, B. Zorn. What is it like to program with artificial intelligence? PPIG 2022. arXiv:2208.06213.
4. M. Fowler. LLMs bring new nature of abstraction. martinfowler.com, 24 June 2025. martinfowler.com/articles/2025-nature-abstraction.html.
5. A. Keles. LLMs could be, but shouldn't be compilers. 6 February 2026. alperenkeles.com/posts/llms-could-be-but-shouldnt-be-compilers/.
6. S. Derosiaux. Semantic closure: why compilers know when they are right and LLMs do not. The Technical Executive, 15 February 2026. sderosiaux.substack.com/p/semantic-closure-why-compilers-know.
7. E. W. Dijkstra. On the foolishness of "natural language programming". EWD667, 1978. In F. L. Bauer, M. Broy (eds.), Program Construction, LNCS 69, Springer, 1979, pp. 51-53. doi:10.1007/BFb0014656.
8. D. L. Parnas. On the criteria to be used in decomposing systems into modules. Communications of the ACM 15(12):1053-1058, 1972. doi:10.1145/361598.361623.
9. J. McCarthy, J. Painter. Correctness of a compiler for arithmetic expressions. Mathematical Aspects of Computer Science, Proceedings of Symposia in Applied Mathematics 19, AMS, 1967, pp. 33-41. doi:10.1090/psapm/019/0242403.
10. X. Leroy. Formal verification of a realistic compiler. Communications of the ACM 52(7):107-115, 2009. doi:10.1145/1538788.1538814.
11. ISO/IEC JTC1/SC22/WG14. N1570: Committee Draft of ISO/IEC 9899:201x (C11), 12 April 2011, sections 3.4.1, 3.4.3 and 3.4.4.
12. B. Meyer. Applying "design by contract". IEEE Computer 25(10):40-51, 1992. doi:10.1109/2.161279.
13. B. H. Liskov, J. M. Wing. A behavioral notion of subtyping. ACM TOPLAS 16(6):1811-1841, 1994. doi:10.1145/197320.197383.
14. S. J. Grossman, O. D. Hart. The costs and benefits of ownership: a theory of vertical and lateral integration. Journal of Political Economy 94(4):691-719, 1986. doi:10.1086/261404.
15. O. Hart, J. Moore. Property rights and the nature of the firm. Journal of Political Economy 98(6):1119-1158, 1990. doi:10.1086/261729.
16. D. Hadfield-Menell, G. K. Hadfield. Incomplete contracting and AI alignment. AIES 2019, pp. 417-422. doi:10.1145/3306618.3314250. arXiv:1804.04268. †
17. S. K. Lahiri. Intent formalization: a grand challenge for reliable coding in the age of AI agents. arXiv:2603.17150, 2026.
18. M. Kleppmann. Prediction: AI will make formal verification go mainstream. 8 December 2025. martin.kleppmann.com/2025/12/08/ai-formal-verification.html.
19. B. Meyer. AI for software engineering: from probable to provable. arXiv:2511.23159, 2025.
20. S. Henniger, S. Chong, N. Amin. Djinnlang: higher-level programming by unambiguous specification with an LLM in the compiler. arXiv:2609.23954, 2026.
21. B. Böckeler. Understanding Spec-Driven-Development: Kiro, spec-kit, and Tessl. martinfowler.com, 15 October 2025. martinfowler.com/articles/exploring-gen-ai/sdd-3-tools.html.
22. T. Mitsui. Pinning Decisions Before Failure: Executable Records of Underspecified Choices in AI-Assisted Code Generation. arXiv:2610.03237, 2026.
23. S. Jha, S. Gulwani, S. A. Seshia, A. Tiwari. Oracle-guided component-based program synthesis. ICSE 2010, pp. 215-224. doi:10.1145/1806799.1806833.
24. S. Jha, S. A. Seshia. A theory of formal synthesis via inductive learning. Acta Informatica 54(7):693-726, 2017. doi:10.1007/s00236-017-0294-5. arXiv:1505.03953.
25. I. Saparina, M. Lapata. Disambiguate First, Parse Later: Generating Interpretations for Ambiguity Resolution in Semantic Parsing. Findings of ACL 2025, pp. 16825-16839. doi:10.18653/v1/2025.findings-acl.863. arXiv:2502.18448.
26. H. Mannila, H. Toivonen. Levelwise search and borders of theories in knowledge discovery. Data Mining and Knowledge Discovery 1(3):241-258, 1997. doi:10.1023/A:1009796218281.
27. D. Gunopulos, R. Khardon, H. Mannila, H. Toivonen. Data mining, hypergraph transversals, and machine learning. PODS 1997, pp. 209-216. doi:10.1145/263661.263684.
28. S. A. Goldman, M. J. Kearns. On the complexity of teaching. Journal of Computer and System Sciences 50(1):20-31, 1995. doi:10.1006/jcss.1995.1003.
29. M. Anthony, G. Brightwell, J. Shawe-Taylor. On specifying Boolean functions by labelled examples. Discrete Applied Mathematics 61(1):1-25, 1995. doi:10.1016/0166-218X(94)00007-Z.
30. G. Bernot, M.-C. Gaudel, B. Marre. Software testing based on formal specifications: a theory and a tool. Software Engineering Journal 6(6):387-405, 1991. doi:10.1049/sej.1991.0040.
31. V. K. Korobkov. On monotone functions of the algebra of logic (in Russian). Problemy Kibernetiki 13:5-28, 1965; G. Hansel. Sur le nombre des fonctions booléennes monotones de n variables. C. R. Acad. Sci. Paris 262:A1088-A1090, 1966. †
32. T. Hegedűs. Generalized teaching dimensions and the query complexity of learning. COLT 1995, pp. 108-117. doi:10.1145/225298.225311. †
33. B. Kovalerchuk, E. Triantaphyllou, A. S. Deshpande, E. Vityaev. Interactive learning of monotone Boolean functions. Information Sciences 94(1-4):87-118, 1996. doi:10.1016/0020-0255(96)00082-5.
34. A. Pelc. Searching games with errors: fifty years of coping with liars. Theoretical Computer Science 270(1-2):71-109, 2002. doi:10.1016/S0304-3975(01)00303-6.
35. D. Merigoux, N. Chataing, J. Protzenko. Catala: a programming language for the law. Proceedings of the ACM on Programming Languages 5(ICFP), article 77, 2021. doi:10.1145/3473582.
36. T. M. Mitchell. The need for biases in learning generalizations. Technical report CBM-TR-117, Rutgers University, 1980.
37. H. Peleg. On the importance of common sense in program synthesis. Talk slides, ML4PL workshop, 2018. hilap.cswp.cs.technion.ac.il.
38. N. Perry, M. Srivastava, D. Kumar, D. Boneh. Do users write more insecure code with AI assistants? ACM CCS 2023, pp. 2785-2799. doi:10.1145/3576915.3623157. arXiv:2211.03622. †
39. S. Ouyang, J. M. Zhang, M. Harman, M. Wang. An empirical study of the non-determinism of ChatGPT in code generation. ACM TOSEM 34(2), 2025. doi:10.1145/3697010. arXiv:2308.02828.
40. R. Alur, R. Bodik, G. Juniwal, M. M. K. Martin, M. Raghothaman, S. A. Seshia, R. Singh, A. Solar-Lezama, E. Torlak, A. Udupa. Syntax-guided synthesis. FMCAD 2013, pp. 1-8. doi:10.1109/FMCAD.2013.6679385. †
41. J. J. Chilenski, S. P. Miller. Applicability of modified condition/decision coverage to software testing. Software Engineering Journal 9(5):193-200, 1994. doi:10.1049/sej.1994.0025. †
42. R. Alur, D. L. Dill. A theory of timed automata. Theoretical Computer Science 126(2):183-235, 1994. doi:10.1016/0304-3975(94)90010-8.
43. P. Wolper. Expressing interesting properties of programs in propositional temporal logic. POPL 1986, pp. 184-193. doi:10.1145/512644.512661. †
44. T. S. Chow. Testing software design modeled by finite-state machines. IEEE TSE 4(3):178-187, 1978. doi:10.1109/TSE.1978.231496; W.-l. Huang, J. Peleska. Complete model-based equivalence class testing. STTT 18(3):265-283, 2016. doi:10.1007/s10009-014-0356-8. †
45. J. W. Cutler et al. Cedar: a new language for expressive, fast, safe, and analyzable authorization. Proceedings of the ACM on Programming Languages 8(OOPSLA1):670-697, 2024. doi:10.1145/3649835. †
46. J. Doyle. A truth maintenance system. Artificial Intelligence 12(3):231-272, 1979. doi:10.1016/0004-3702(79)90008-0; J. de Kleer. An assumption-based TMS. Artificial Intelligence 28(2):127-162, 1986. doi:10.1016/0004-3702(86)90080-9.
47. T. J. Green, G. Karvounarakis, V. Tannen. Provenance semirings. PODS 2007, pp. 31-40. doi:10.1145/1265530.1265535.
48. A. Horn, D. Kroening. Faster linearizability checking via P-compositionality. FORTE 2015, LNCS 9039, pp. 50-65. doi:10.1007/978-3-319-19195-9_4. arXiv:1504.00204. †
49. S. Fakhoury, A. Naik, G. Sakkas, S. Chakraborty, S. K. Lahiri. LLM-based test-driven interactive code generation: user study and empirical evaluation. IEEE TSE 50(9):2254-2268, 2024. doi:10.1109/TSE.2024.3428972. arXiv:2404.10100.
50. S. Greco, V. Mousseau, R. Słowiński. Ordinal regression revisited: multiple criteria ranking using a set of additive value functions. European Journal of Operational Research 191(2):416-436, 2008. doi:10.1016/j.ejor.2007.08.013. †
51. Y. S. Abu-Mostafa. Hints. Neural Computation 7(4):639-671, 1995. doi:10.1162/neco.1995.7.4.639. †
52. J. F. Horty. Rules and reasons in the theory of precedent. Legal Theory 17(1):1-33, 2011. doi:10.1017/S1352325211000036; J. F. Horty, T. J. M. Bench-Capon. A factor-based definition of precedential constraint. Artificial Intelligence and Law 20(2):181-214, 2012. doi:10.1007/s10506-012-9125-8. †
53. T. Y. Chen, S. C. Cheung, S. M. Yiu. Metamorphic testing: a new approach for generating next test cases. Technical report HKUST-CS98-01, Hong Kong University of Science and Technology, 1998. arXiv:2002.12543.
54. T. Y. Chen, T. H. Tse, Z. Q. Zhou. Semi-proving: an integrated method for program proving, testing, and debugging. IEEE TSE 37(1):109-125, 2011. doi:10.1109/TSE.2010.23.
55. eparenti. reliance, a proof of concept. github.com/project-reliance/reliance, 2026. This repository; stage 3 is described in `docs/interface.md`.
