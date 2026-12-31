# Running a compiler campaign on Sprites 2

## Create or reconnect

Install a current flyctl on your computer. Substitute your Fly organization
and a unique Sprite name in the [Sprites 2 quickstart](https://docs.fly.io/sprites/quickstart)
commands below. For an existing session, skip this block and
[reattach](#detach-and-return). For a new session on an existing Sprite,
skip creation.

```sh
fly auth login
fly sprites create -o my-org compiler --skip-console
fly sprites console -o my-org -s compiler
```

For a new campaign, enter the repository checkout and check
`git status -sb`. Select the branch containing the previous optimizations
and these documents. On a fresh Sprite, transfer the checkout or clone
the branch if it has been pushed. Local commits only exist on the original
Sprite until transferred.

Inside the Sprite, run these commands from the clean repository root.
Keep the current branch to continue there, or create a new branch
from that same revision with `git switch -c codex/new-campaign`.

```sh
cat /.fly/AGENTS.md /opt/s2-default/README.md
git status -sb
git rev-parse HEAD
mise install go@1.26.11
mise exec go@1.26.11 -- go version
mise exec go@1.26.11 -- go mod download
mise exec go@1.26.11 -- go build -o /tmp/djnz51-baseline ./cmd/djnz51
mise exec go@1.26.11 -- go version -m /tmp/djnz51-baseline
```

Check .tool-versions for changes. Plain go can resolve to the image version.
The [benchmark example](#reproduce-the-build-comparison) uses files in
this repository. If using additional firmware, keep its checkout and
measurement artifacts outside the repository.

## Start an interactive goal

Check `date -u` and pick an absolute UTC deadline. For a new campaign,
put the new deadline and starting revision at the top of PROGRESS.md.
Mark previous cutoffs as historical. Run `codex` in the Sprite console
from the repository root, sign in when prompted, check `/status` and
select automatic approval review in `/permissions` if available. Some actions can still
require a decision. Give Codex the following prompt, replacing the date,
branch and baseline revision for this run.

> /goal Until YYYY-MM-DD HH:MM UTC follow AGENTS.md and
> docs/development/optimization-work/BRIEF.md on codex/new-campaign.
> Read PROGRESS.md on every continuation and honor any revised deadline.
> Use START_SHA as the fixed baseline. Prioritize multi-file open-source
> C11 applications with ordinary abstractions. Isolate costs with generated
> probes, verify behavior independently and compare complete linked images.
> Check firmware size and paired cold, unchanged and edited build times using
> both a shared header edit and a local source edit. Save evidence and
> next steps in PROGRESS.md, commit locally and checkpoint milestones.
> Keep iterating until wrap-up time.
> Stop at the deadline or usage limit. Never apply a
> reset or schedule restarts after a usage limit.

Check /goal for an active objective and record the thread ID from /status.
The cutoff is an instruction to the agent. Allow time for tests and handoff.
Check progress with `git status -sb` and `git log -3 --oneline`.
Save a working milestone with `sprite-env checkpoint create --comment "Compiler baseline verified"`.

## Detach and return

In the [Sprite console](https://docs.fly.io/flyctl/cmd/fly_sprites_console),
press **`Ctrl+\`** while Codex is running. Leave Codex and its shell open.
From your own computer, list sessions and pick the original one to
[reattach](https://docs.fly.io/flyctl/cmd/fly_sprites_attach).

```sh
fly sprites sessions list -o my-org -s compiler
fly sprites attach -o my-org -s compiler
```

A running shell session [keeps the Sprite awake](https://docs.fly.io/sprites/sprites-2/troubleshooting).
You can leave the idle timeout alone. When the campaign ends, reattach,
review the handoff and exit Codex and the shell so the Sprite can idle.

If the session has ended, open a new console. Check the UTC deadline,
branch and running jobs before using `codex resume THREAD_ID` in the
original checkout. Resume only if time remains and no other agent is
working there. Verify the active goal and cutoff before continuing.

## Reproduce the build comparison

Build an executable from each clean revision with the same Go version
and record `go version -m` for both. Set `BEFORE` and `AFTER` to their
absolute paths. From the repository, compare all public workloads with

```sh
python3 benchmarks/rebuild/compare_images.py "$BEFORE" "$AFTER"
```

To try the timing procedure with the public `combined` benchmark, stage
the files in the layout expected by `firmware_measure.py`. The runner
compiles `src/*.c` with `-target efm8sb10f8g -DNDEBUG -Iinc -html` and
edits a temporary copy. This small program checks the workflow. Use a
representative application to assess build-time regressions.

```bash
FIRMWARE=$(mktemp -d)
mkdir "$FIRMWARE/src" "$FIRMWARE/inc"
cp benchmarks/combined/main.c benchmarks/format/format.c benchmarks/pixels/pixels.c "$FIRMWARE/src/"
cp benchmarks/format/format.h benchmarks/pixels/pixels.h "$FIRMWARE/inc/"
EDIT_FILE=inc/pixels.h
OLD='PIXEL_SHIFT_MASK 7'
NEW='PIXEL_SHIFT_MASK 3'
```

For a different compatible project, set `FIRMWARE` to its root and
`EDIT_FILE` to a relative path. Choose a unique `OLD` string and a
replacement `NEW` that changes the linked image. Keep private project
details and raw results outside the repository. Run one measurement at
a time with no concurrent tests.

The following Bash example runs six alternating pairs, candidate first.
It writes one file per run in the argument order shown.

```bash
results=$(mktemp -d)
run_pairs() {
    local i=0 compiler
    for compiler in "$@"; do
        i=$((i+1))
        python3 benchmarks/rebuild/firmware_measure.py "$compiler" "$FIRMWARE" \
            --workers 4 --edit-file "$EDIT_FILE" --old "$OLD" --new "$NEW" \
            > "$results/$i.jsonl" || return 1
    done
}
run_pairs "$AFTER" "$BEFORE" "$BEFORE" "$AFTER" "$AFTER" "$BEFORE" \
          "$BEFORE" "$AFTER" "$AFTER" "$BEFORE" "$BEFORE" "$AFTER"
```

For the second edit, set `EDIT_FILE=src/main.c`, `OLD='request == 3'` and
`NEW='request == 4'` for the public example. Rerun the entire pairs block
with a fresh results directory and the same unedited firmware.
Keep the two sets of medians separate.
Only use complete successful runs. Compare medians by compiler and
case. Report cold, unchanged, edited and fresh edited results separately,
including CPU seconds, peak RSS and linked memory use. Recheck noisy
comparisons using the thresholds in [the brief](BRIEF.md). A changed
image requires independent behavior checks even if cache validation passes.
