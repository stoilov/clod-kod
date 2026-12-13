# Phase 1 specification: the first quantum tools

Status: **draft for review**. Nothing here is built yet.

Phase 1 turns qubike from a general coding assistant into a research assistant that can run quantum experiments, record them, and plot them. At the end of it, a single prompt such as

> Run a repetition-code threshold study for distances 3, 5 and 7, and plot it.

produces a logged run, a table of results, a threshold estimate and a figure. The answer cites the run ID, and every number in it matches the recorded results.

The plan (`docs/PLAN.md`) says *what* and *why*. This document says exactly *how* for phase 1: the components, the tool arguments and outputs, the file formats, the error cases and the tests that decide when phase 1 is done.

## 1. Scope

**In phase 1:**

| Item | Purpose |
|---|---|
| Python worker | A persistent Python process that qubike talks to |
| `python` tool | Run Python code in that persistent session |
| Experiment log | Every recorded run gets an ID and a folder with parameters, versions, results and figures |
| `qec_experiment` tool | Error-correction sweeps with Stim, sinter and PyMatching |
| `plot` tool | Threshold plots and simple line/scatter plots from recorded runs |
| Prompt guidance | The model cites run IDs and never states numbers no tool returned |
| Tests | Go tests, Python tests and one end-to-end evaluation task |

**Not in phase 1** (later phases, per the plan):

- bivariate bicycle codes, custom check matrices, BP-OSD and union-find decoders;
- biased, erasure and leakage noise models;
- background jobs that outlive a qubike session (comes with `qubike serve`, phase 2);
- `simulate`, `circuit_info`, `verify`, `code_params`;
- the web app and interactive views;
- toolkits for areas other than error correction.

Phase 1 is built so these slot in without changes to the worker protocol or the run log format.

## 2. Architecture

```
qubike (Go)                                 Python worker (venv)
─────────────────────────                   ──────────────────────────────
agent loop                                  worker.py  (JSON lines on a private pipe)
  └─ tools: python, qec_experiment, plot ──▶   ├─ exec of user code (python tool)
       internal/lab  (process, protocol)        ├─ qubike.qec    (qec_experiment)
                                                ├─ qubike.plots  (plot)
                                                └─ qubike.runlog (experiment log)
```

- **One worker per qubike session**, started the first time a lab tool is used. Sessions that never use a lab tool never start Python.
- **Go side:** a new package `internal/lab` manages the worker process and the protocol. The three tools are thin wrappers in `internal/tools`, registered only when a worker can be started (see §2.3).
- **Python side:** a package `qubike` shipped in the repository under `python/qubike/`. qubike adds the folder to `PYTHONPATH` when starting the worker, so nothing has to be installed into the venv.
- **The Python code does all the physics.** Go only moves requests and results, formats them for the model and the screen, and enforces timeouts.

### 2.1 Protocol

JSON lines (one JSON object per line, UTF-8). qubike writes requests to the worker's stdin; the worker writes responses and events to a private pipe.

**Keeping the channel clean.** User code, C extensions and subprocesses can print anything. At start-up the worker:

1. duplicates its original stdout file descriptor and keeps the duplicate as the protocol channel;
2. points file descriptors 1 and 2 at capture files, so everything printed by user code, extensions and child processes goes there, not into the protocol.

This works the same way on Windows, macOS and Linux.

**Request:**
```json
{"id": 7, "op": "exec", "args": {"code": "...", "timeout": 120}}
```

**Responses and events** carry the request `id`:
```json
{"id": 7, "type": "progress", "done": 3, "total": 12, "note": "d=5 p=0.004"}
{"id": 7, "type": "result", "ok": true, "data": {...}}
{"id": 7, "type": "result", "ok": false, "error": {"kind": "exception", "message": "...", "traceback": "..."}}
```

**Operations:**

| `op` | Used by | Notes |
|---|---|---|
| `hello` | start-up | Returns worker and package versions; checks the required packages import |
| `exec` | `python` tool | Runs code in the persistent namespace |
| `qec` | `qec_experiment` | Runs a sweep, sends `progress` events |
| `plot` | `plot` | Makes a figure from a recorded run |
| `shutdown` | end of session | Clean exit |

One request at a time. qubike doesn't send a new request until the previous one has a `result`.

### 2.2 Interrupts, timeouts and crashes

- **Ctrl+C or a timeout** stops the current request by **killing the worker** (its whole process tree, as the bash tool already does on each platform). Python code can't be interrupted reliably inside C extensions, so a restart is the only dependable stop.
- The next lab tool call starts a fresh worker. The tool result tells the model plainly: *"The Python session was restarted; variables and imports from earlier calls are gone."*
- A worker that exits on its own (crash, out of memory) is handled the same way, and its last captured output is included in the error.
- **`qec_experiment` keeps its progress across a stop** through sinter's resume file (§4.4), so a stopped sweep can be continued instead of restarted.

### 2.3 Finding Python

In this order:

1. the `python` setting in qubike's config file, if set;
2. the active virtual environment (`VIRTUAL_ENV`);
3. the venv created by the start scripts: `~/qubike-lab` (`%USERPROFILE%\qubike-lab` on Windows);
4. `python3`, then `python`, on `PATH`.

The `hello` operation checks that `stim`, `sinter`, `pymatching`, `numpy` and `matplotlib` import. If any is missing, the lab tools are not offered to the model, and `/status` shows which package is missing and the command to install it. qubike's other tools work as before.

### 2.4 Windows

- The worker runs under `python.exe` from the venv, not through Git Bash.
- sinter uses multiprocessing, which on Windows re-imports the main module in every child process. All sinter calls happen inside the `qubike` package behind a proper `if __name__ == "__main__":` structure, never in code the model writes, so the model can't break this.
- Paths in results are given in the platform's native form.

## 3. The `python` tool

Runs Python code in the persistent session. Variables, imports and functions stay between calls until the worker restarts.

**Arguments** (in this order in the schema, as for all tools):

| Name | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `code` | string | yes | | Python source to run |
| `timeout` | integer | no | 120 | Seconds; maximum 600 |
| `record` | string | no | | If set, the call becomes a recorded run with this short name (§5) |

**Behaviour:**

- The code runs with the project folder as the working directory.
- If the last statement is an expression, its `repr` is returned, as in a notebook.
- Requires approval, like `bash`: it can do anything on the machine.

**Result given to the model:**
```
stdout/stderr (trimmed to 10,000 characters, start and end kept)
→ value of the last expression (trimmed to 2,000 characters)
files created or changed in the project folder: results/rep.csv, fig.png
run: R0007                         (only with record)
```

On an exception: the output so far, then the traceback with frames from the worker itself removed, so the model sees only its own code.

## 4. The `qec_experiment` tool

Runs an error-correction sweep: builds circuits, samples them with Stim, decodes with PyMatching through sinter, and records the result.

### 4.1 Arguments

| Name | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `code` | string | yes | | `repetition`, `surface` (rotated surface code) or `color` |
| `distances` | integer list | yes | | Odd distances, e.g. `[3, 5, 7]`; each 3–25 |
| `noise` | number list | yes | | Physical error rates p, e.g. `[0.001, 0.003, 0.01]`; each 0 < p < 0.5 |
| `basis` | string | no | `z` | Which logical observable is protected: `z` or `x`. Not used for `repetition` |
| `rounds` | integer | no | d | Rounds of syndrome measurement; default equals each distance |
| `max_shots` | integer | no | scales with d | Per (distance, p) point; see below |
| `max_errors` | integer | no | 200 | Stop a point early after this many logical errors |
| `time_limit` | integer | no | 600 | Seconds for the whole sweep; maximum 3,600 |
| `name` | string | no | from `code` | Short name used in the run folder's name |
| `resume` | string | no | | A run ID to continue after a stop |

**Default shot budget.** Larger codes have much lower logical error rates, so they need more shots to see enough errors. Unless `max_shots` is given, each point gets

  max_shots(d) = 1,000,000 × 2^((d − 3) / 2)

that is 1M shots for d = 3, 2M for d = 5, 4M for d = 7 and 8M for d = 9, capped at 100M. Points still stop early at `max_errors`, so high-noise points finish quickly, and `time_limit` bounds the whole sweep. The tool result says when a point ran out of shots before reaching `max_errors`.

The noise model is Stim's built-in uniform circuit-level noise: every gate, reset and measurement fails with probability p. The argument is called `noise` so that later phases can accept a richer object (biased, erasure) in the same place.

`color` uses Stim's generated color code circuits and is decoded with PyMatching through Stim's detector error model. If tests show the results for color codes are too poor with matching to be useful, `color` is dropped from phase 1 rather than shipped with misleading numbers.

### 4.2 Validation

Rejected before anything runs, with a message telling the model what to change:

- an even distance, or a distance outside 3–25;
- an error rate outside (0, 0.5);
- more than 60 (distance, p) points in one call;
- `rounds` above 100;
- an estimate (from the circuit size and `max_shots`) that the sweep needs far more than `time_limit`. The message suggests fewer shots or fewer points.

### 4.3 Progress

While running, the worker sends a `progress` event after each batch. qubike shows it on the status line, for example:

```
⠼ qec_experiment surface d=5 p=0.004 · 7/12 points · 41s
```

No approval is needed: the tool only runs simulations and writes into the run folder.

### 4.4 Stopping and resuming

sinter writes each finished batch to `experiments/<run-id>/sinter.csv` as it goes. After a stop, `qec_experiment` with `resume: <run-id>` reuses the same parameters and continues from what is already sampled. The run's `status` records `stopped`, then `done`.

### 4.5 Result given to the model

The numbers below are illustrative, not real results.

```
run R0042 · done in 3m12s · rotated surface code, basis z, rounds = d, circuit-level noise

 d    p        logical error rate   95% interval           shots      errors
 3    0.0010   2.1e-04              [1.8e-04, 2.4e-04]     1000000    210
 5    0.0010   1.3e-05              [8.9e-06, 1.9e-05]     2000000    26
 ...

threshold estimate: p ≈ 0.007 (curves for d=3 and d=5 cross between 0.005 and 0.010)
notes:
- d=7 at p=0.001: 0 errors in 4,000,000 shots; rate < 7.5e-07 (upper bound only)
figure: experiments/R0042-surface/figures/threshold.png
```

- **Logical error rate per shot**, with a 95% interval (Wilson score interval). Per-round rates are a later addition.
- **Threshold estimate:** where neighbouring distances' curves cross, found by interpolating on a log scale between measured points. It is reported only as a range between two measured noise values, never as a single precise number, and labelled an estimate.
- **Notes** flag anything that makes the numbers weaker:
  - points with zero errors (only an upper bound is known);
  - points stopped by `time_limit` before `max_errors`;
  - no crossing in the sampled range (then no threshold is reported, and the note says whether to try lower or higher p);
  - curves that don't behave monotonically, a sign of too few samples.
- A threshold plot is always made (§6).

## 5. The experiment log

Every `qec_experiment` call, and every `python` call with `record`, creates a run.

### 5.1 Run IDs

A running number per project: `R0001`, `R0002`, … (`R10000` after `R9999`). Short enough to say and to cite in a paper ("run R0042"). The next number is one more than the highest in `experiments/index.jsonl`; a lock file stops two runs from taking the same number.

Each run's folder is named `<id>-<name>`, for example `R0042-surface`, so folders are readable at a glance. `<name>` is lower-case letters, digits and hyphens, at most 24 characters. Tools and answers use the ID alone; it is unique within the project.

### 5.2 Folder layout

```
<project>/experiments/
  index.jsonl                       one line per run: id, time, tool, name, status, headline
  R0042-surface/
    run.json                        what was run, how, and with what
    results.json                    the numbers, machine-readable
    results.csv                     the same table, for spreadsheets and plot
    figures/threshold.png, .svg
    code/                           the exact Python that ran (python tool) or the generated circuits' description
    log.txt                         captured output
    sinter.csv                      raw sinter statistics (qec_experiment)
```

### 5.3 `run.json`

```json
{
  "id": "R0042",
  "tool": "qec_experiment",
  "name": "surface",
  "status": "done",
  "started": "2026-12-12T15:30:04Z",
  "duration_s": 192.4,
  "args": {"code": "surface", "distances": [3,5,7], "noise": [0.001,0.003,0.01]},
  "seed": 1234567,
  "versions": {"python": "3.12.4", "stim": "1.14.0", "sinter": "1.14.0", "pymatching": "2.2.1", "numpy": "2.1.0", "qubike": "0.5.0"},
  "project_git": {"commit": "3f2c1ab", "dirty": false},
  "os": "windows"
}
```

**Privacy:** the record holds the operating system name only. No host name, user name, hardware model, memory size or IP address, since run folders may end up in a public repository or a paper's data.

### 5.4 What gets committed

- `run.json`, `results.json`, `results.csv`, `figures/`, `code/` and `index.jsonl` are small and meant to be committed with the research.
- `sinter.csv` and any file over 5 MB are listed in a generated `experiments/.gitignore`.

### 5.5 Reproducibility

Every run stores its seed. Running the same arguments and seed with the same package versions gives the same results. A test checks this (§9).

## 6. The `plot` tool

Makes figures from recorded runs, so plots always come from logged data.

**Arguments:**

| Name | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `run` | string | yes | | Run ID, or a list of run IDs to overlay |
| `kind` | string | no | `threshold` for qec runs, else `line` | `threshold`, `line` or `scatter` |
| `x`, `y` | string | for `line`/`scatter` | | Column names in the run's `results.csv` |
| `group` | string | no | | Column that splits the data into series |
| `log_x`, `log_y` | boolean | no | true for `threshold` | Logarithmic axes |
| `title` | string | no | | Figure title |

**Threshold plot:** logical error rate against physical error rate, one series per distance, log–log axes, 95% intervals as error bars, zero-error points drawn as upper-bound markers, and the threshold range shaded if one was found.

**Output:** PNG (for the terminal and phone) and SVG (for papers) in the run's `figures/` folder. The tool returns the paths and a one-line description of what's plotted. It needs no approval.

Figures use a fixed, colour-blind-safe palette, readable on a phone screen.

## 7. Prompt guidance

When the lab tools are available, the system prompt gains a short section:

- Use `qec_experiment` for error-correction sweeps instead of writing Stim code by hand.
- **Every number in an answer must come from a tool result in this conversation, and comes with its run ID.**
- Never estimate or recall a logical error rate or threshold from memory and present it as a result. Known values from the literature may be mentioned only as such, e.g. "the literature reports about 1% for the surface code".
- Report the tool's notes (zero-error points, no crossing) instead of hiding them.

In small-model mode the same rules apply. The tool descriptions are kept short so they fit small context windows.

## 8. Changes to existing parts of qubike

- `/status` shows the worker state: not started, running (with the Python path and package versions), or unavailable (with the reason).
- The status line shows `qec_experiment` progress (§4.3).
- qubike's config gains an optional `python` setting (§2.3).
- The README's tools table lists the three new tools.
- `scripts/requirements-quantum.txt` stays the single list of Python packages; the worker's `hello` checks against it.

## 9. Acceptance tests

Phase 1 is done when all of these pass.

**Go (`go test ./...`)**, with a fake worker script:

- protocol: request/response, progress events, malformed lines;
- a worker that prints to stdout or crashes mid-request: the protocol is unaffected, and the model gets a clear message;
- timeout and Ctrl+C kill the worker, and the next call starts a new one with the "session restarted" notice;
- argument validation for all three tools;
- Python discovery order (§2.3);
- the lab tools are hidden when a required package is missing.

**Python (`pytest python/`):**

- a repetition-code sweep (d = 3, 5; a few p values) finishes in under 30 seconds and produces every file in §5.2;
- the same seed gives the same `results.json`;
- the threshold estimator finds the crossing on synthetic data, reports none when curves don't cross, and flags zero-error points;
- Wilson intervals match known values;
- `run.json` contains no host name, user name or hardware information;
- resuming a stopped run continues instead of starting over;
- `plot` makes PNG and SVG files for a threshold and a line plot.

**End to end (`qubike-eval`):** a new task, *"Run a repetition-code threshold study for distances 3, 5 and 7, and plot it."* It passes when:

- a run folder and a threshold figure exist;
- the answer cites the run ID;
- every number in the answer appears in that run's `results.json`.

Run with at least one 7–8B model and one small model.

**Platforms:** the Go tests and Python tests pass on Linux in CI and are run by hand on Windows and macOS before phase 1 is merged.

## 10. Build order

1. Python worker and protocol, with the `python` tool. Usable on its own.
2. Run log, then `record` for the `python` tool.
3. `qec_experiment` with the repetition code, then the surface code, then the color code if its results are good enough.
4. `plot`.
5. Prompt guidance, `/status`, README, and the end-to-end task.

Each step is a separate pull request.

## 11. Decisions

These were the open questions in the first draft, now decided:

1. **Where runs are stored:** `experiments/` in the project folder.
2. **Run ID format:** a running number per project, `R0042` (§5.1).
3. **Default shot budget:** scales with distance (§4.1).
4. **Approval for `qec_experiment`:** not needed for now. The `python` tool still asks, like `bash`, because it can run any code.
