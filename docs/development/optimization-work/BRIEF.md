# Compiler optimization work

Improve the size of complete linked 8051 images for idiomatic C11. For a new
campaign, follow [Sprites 2 setup](SPRITES.md), record the clean starting HEAD
and a new UTC cutoff in [PROGRESS.md](PROGRESS.md), and build a baseline from
that revision. On continuation, check UTC against the latest cutoff for that
campaign. Reserve time for verification and handoff.

## Choose work from real applications

Prioritize small, license-compatible open-source applications with several
translation units. Look for ordinary abstractions such as helper functions,
structs passed by pointer, state machines and table-driven dispatch. Keep the
call graph and module boundaries intact when they affect code generation.
Record upstream revision, license, attribution and adaptations with each
fixture.

1. Build the application and inspect the linked map and listing for recurring
   costs. Rank opportunities by total bytes across callers. Use a generated
   probe to isolate the cause and a case where the transformation is unsafe.
2. Where practical, compare an idiomatic version with an equivalent hand-written
   simplification on the same inputs. Use that gap to guide investigation.
   Measure the compiler change on identical, unmodified sources in both builds.
3. Check results independently in the simulator, including boundary inputs,
   aliasing, volatile accesses and interrupts where relevant. Follow the
   [optimizer](../optimizer.md) and [testing](../testing.md) guides.
4. Rebuild the full application and existing public suite. Separate application
   results from probe results. Report flash including startup and tables,
   frame usage, stack and memory placement. Explain tradeoffs and distinguish
   measured cycle costs from estimates. Compare each candidate with its parent
   and the cumulative result with the campaign baseline.

## Guard firmware and build time

Use the [public multi-file example](SPRITES.md#reproduce-the-build-comparison)
to check the procedure. For representative timings, choose a larger firmware
project you can build, public or private. Track flash, RAM and stack even when
the targeted idiom is absent. Test a shared header edit and a separate change
in one source file to exercise different cache invalidation paths. Verify each
edit changes the image and compare incremental outputs to clean outputs for
the same input and compiler. Report each edit separately. If time is short,
identify any untested cases.

For timing review, use at least three pairs per case and alternate which
binary runs first. Investigate any slowdown. Flag median wall time increases
over 5% (and at least 50 ms for unchanged builds). Repeat noisy comparisons
and hold back changes that consistently cross this threshold. Report small
changes and inconclusive results too. Smaller differences can also be
meaningful.

Establish the firmware project's build procedure and a baseline before
evaluating changes. Compare repeated paired measurements under the same
configuration, reporting wall time, CPU and memory where practical. Do not
commit private source, vendor headers, credentials, local paths or generated
listings. Record public inputs, commands and environment details. Keep private
project identifiers, revisions and exact edits in separate local notes.
Publish only anonymized measurements. If access or reproducibility is blocked,
record the limitation and do not claim the performance requirement has passed.

## Handoff

Work autonomously. Make reasonable technical decisions, run focused and
repository-required checks, repair failures, and record decisions and next
steps in `PROGRESS.md`. Keep changes reviewable on this branch. Checkpoint
working milestones. Ask for input only when needed to unblock work or for
actions requiring authorization. Use available tokens freely, but do not apply
or activate available resets or arrange automatic continuation after a usage
limit.
